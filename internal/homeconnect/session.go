// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package homeconnect

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SukramJ/go-bridgeui/diagreport"
)

// SessionConfig parameterises a session.
type SessionConfig struct {
	AppName     string
	AppID       string
	SendTimeout time.Duration
	// HandshakeTimeout bounds the dial, up to the open WebSocket, and after
	// it the wait for the appliance's first message.
	HandshakeTimeout time.Duration
	// Heartbeat is the interval of the active WebSocket ping probe
	// (docs/01-protocol.md §1). Zero disables the probe; drops are then
	// only detected when the blocking read fails.
	Heartbeat time.Duration
	Logger    *slog.Logger

	// Injectable for deterministic tests; defaults to a real time.Ticker
	// (mirrors ReconnectConfig's sleep injection).
	heartbeatTick func(time.Duration) (<-chan time.Time, func())
}

// Session drives the message layer on top of a Socket: it performs the
// handshake, assigns msgIDs, correlates RESPONSEs and routes NOTIFYs.
// Implements the handshake/session per docs/01-protocol.md §6.
type Session struct {
	socket Socket
	cfg    SessionConfig
	logger *slog.Logger

	mu              sync.Mutex
	sID             int
	lastMsgID       int
	serviceVersions map[string]int

	pendingMu sync.Mutex
	pending   map[int]pendingRequest

	cur *connState // guarded by mu

	notifyMu      sync.RWMutex
	notifyHandler func(*Message)
}

// connState bundles the state scoped to one connection attempt. Each
// Connect creates a fresh instance, so a stale receive loop can never
// touch a newer connection's channels. dropped is closed by the receive
// loop alone (its single owner); hbDone is nil unless a heartbeat probe
// was started and is closed when that goroutine exits.
type connState struct {
	initCh  chan *Message
	recvErr chan error
	dropped chan struct{}
	hbDone  chan struct{}
	cancel  context.CancelFunc
	// ctx ends with the connection.
	ctx context.Context //nolint:containedctx // the lifetime of the connection, not of a call

	// ready is set when the handshake is complete; guarded by Session.mu.
	ready bool
	// unanswered counts the requests in a row that got no answer since.
	unanswered atomic.Int32
	// repeats are the initial queries that are asked again.
	repeats sync.WaitGroup
}

// maxUnanswered is how many requests in a row may stay without an answer. An
// appliance whose application hangs may still answer the ping, and its values
// would be shown as live for ever.
const maxUnanswered = 2

// The initial queries an appliance refuses are repeated with a pause that
// doubles from the first to the longest, this many times.
const (
	queryRetryFirst = 5 * time.Second
	queryRetryMax   = 5 * time.Minute
	queryRetries    = 10
)

// NewSession builds a session around socket.
func NewSession(socket Socket, cfg SessionConfig) *Session {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.SendTimeout == 0 {
		cfg.SendTimeout = 20 * time.Second
	}
	if cfg.HandshakeTimeout == 0 {
		cfg.HandshakeTimeout = 60 * time.Second
	}
	if cfg.AppName == "" {
		cfg.AppName = "go-homeconnect2mqtt"
	}
	if cfg.heartbeatTick == nil {
		cfg.heartbeatTick = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTicker(d)
			return t.C, t.Stop
		}
	}
	return &Session{
		socket:          socket,
		cfg:             cfg,
		logger:          cfg.Logger,
		serviceVersions: map[string]int{},
		pending:         map[int]pendingRequest{},
	}
}

// OnNotify registers the handler invoked for every non-response message
// once the session is connected (NOTIFY /ro/values etc.).
func (s *Session) OnNotify(fn func(*Message)) {
	s.notifyMu.Lock()
	s.notifyHandler = fn
	s.notifyMu.Unlock()
}

// ServiceVersion returns the negotiated version of a service ("ci", "ro").
func (s *Session) ServiceVersion(service string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.serviceVersions[service]
	return v, ok
}

// initRequests is the largest number of requests one attempt waits for: the
// five of docs/01-protocol.md §6.2 and the two of §6.3.
const initRequests = 7

// ConnectLimit is the longest an attempt can take when every step of it uses
// up its own timeout: the dial, the wait for the first message and each
// request. It bounds the attempt as a whole (ReconnectConfig.ConnectTimeout).
func ConnectLimit(handshake, send time.Duration) time.Duration {
	return 2*handshake + initRequests*send
}

// Connect dials the socket, starts the receive loop and runs the full
// handshake. It returns once the appliance is CONNECTED and post-init has
// been attempted. A failed handshake tears the connection down again: no
// goroutine or socket survives a failed attempt (docs/05-resilience.md).
func (s *Session) Connect(ctx context.Context) error {
	s.teardownCurrent()
	dialCtx, dialed := context.WithTimeout(ctx, s.cfg.HandshakeTimeout)
	err := s.socket.Connect(dialCtx)
	dialed()
	if err != nil {
		return err
	}
	s.resetState()
	// The receive loop lives as long as the connection, not as long as the
	// caller's (possibly deadline-bound) connect context; Close cancels it.
	loopCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	cs := &connState{
		initCh:  make(chan *Message, 1),
		recvErr: make(chan error, 1),
		dropped: make(chan struct{}),
		cancel:  cancel,
		ctx:     loopCtx,
	}
	s.mu.Lock()
	s.cur = cs
	s.mu.Unlock()
	go s.receiveLoop(loopCtx, cs)
	if err := s.handshake(ctx, cs); err != nil {
		s.teardownCurrent()
		return exchangeErr(ctx, err)
	}
	if s.cfg.Heartbeat > 0 {
		hb := make(chan struct{})
		s.mu.Lock()
		cs.hbDone = hb
		s.mu.Unlock()
		go s.heartbeatLoop(loopCtx, cs, hb)
	}
	s.mu.Lock()
	cs.ready = true
	s.mu.Unlock()
	return nil
}

// current is the connection whose handshake is complete, nil when there is none.
func (s *Session) current() *connState {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil || !s.cur.ready {
		return nil
	}
	return s.cur
}

// noteUnanswered counts a request on cs that got no answer and ends the
// connection at [maxUnanswered].
func (s *Session) noteUnanswered(cs *connState) {
	if cs == nil || cs.unanswered.Add(1) != maxUnanswered {
		return
	}
	s.logger.Warn("homeconnect.no_answers", slog.Int("requests", maxUnanswered),
		slog.String("consequence", "the connection is made anew"))
	cs.cancel() // ends the receive loop, which reports the drop
}

// exchangeErr marks err as an ErrHandshakeTimeout when the time of the whole
// attempt ran out while the appliance was connected.
func exchangeErr(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) && !errors.Is(err, ErrHandshakeTimeout) {
		return fmt.Errorf("%w: %w", ErrHandshakeTimeout, err)
	}
	return err
}

// Close cancels the receive loop and tears down the socket.
func (s *Session) Close() error {
	s.mu.Lock()
	cs := s.cur
	s.mu.Unlock()
	if cs != nil {
		cs.cancel()
	}
	return s.socket.Close()
}

// teardownCurrent stops the current connection attempt's goroutines (the
// receive loop and, if started, the heartbeat probe and the repeated queries)
// and closes the socket. It joins them before returning, so a later redial can never
// race a stale loop — in particular a stale heartbeat that decided to close
// the shared socket must have done so before a successor connection exists.
func (s *Session) teardownCurrent() {
	s.mu.Lock()
	prev := s.cur
	s.cur = nil
	s.mu.Unlock()
	if prev == nil {
		return
	}
	prev.cancel()
	_ = s.socket.Close()
	<-prev.dropped
	if prev.hbDone != nil {
		<-prev.hbDone
	}
	prev.repeats.Wait()
}

func (s *Session) resetState() {
	s.mu.Lock()
	s.sID = 0
	s.lastMsgID = 0
	s.serviceVersions = map[string]int{}
	s.mu.Unlock()

	s.pendingMu.Lock()
	for id, p := range s.pending {
		close(p.ch)
		delete(s.pending, id)
	}
	s.pending = map[int]pendingRequest{}
	s.pendingMu.Unlock()
}

// Disconnected returns a channel closed when the current connection's
// receive loop terminates (drop or context cancel). Valid for the
// connection established by the most recent Connect.
func (s *Session) Disconnected() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return nil
	}
	return s.cur.dropped
}

// receiveLoop reads frames and dispatches them until the socket errors or
// the context is cancelled. It is the sole closer of cs.dropped.
func (s *Session) receiveLoop(ctx context.Context, cs *connState) {
	defer close(cs.dropped)
	for {
		text, err := s.socket.Receive(ctx)
		if err != nil {
			select {
			case cs.recvErr <- err:
			default:
			}
			s.failPending(err)
			return
		}
		msg, err := DecodeMessage([]byte(text))
		if err != nil {
			s.logger.Warn("homeconnect.decode", slog.String("err", err.Error()))
			continue
		}
		s.safeDispatch(msg, cs)
	}
}

// safeDispatch isolates a panic in the notify/update path: the message data
// is appliance-controlled, and one malformed frame must drop that frame,
// not the daemon (docs/05-resilience.md, per-device isolation).
func (s *Session) safeDispatch(msg *Message, cs *connState) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("homeconnect.dispatch_panic",
				slog.String("resource", msg.Resource), slog.Any("panic", r))
		}
	}()
	s.dispatch(msg, cs)
}

// heartbeatLoop actively probes the peer (docs/01-protocol.md §1). A failed
// ping closes the socket, which drops the receive loop and lets the
// reconnect manager react — a silently dead peer would otherwise keep
// stale state online until TCP keepalive notices, minutes later. done is
// closed on exit; teardownCurrent joins it so this goroutine's socket
// close can never hit a successor connection.
func (s *Session) heartbeatLoop(ctx context.Context, cs *connState, done chan<- struct{}) {
	defer close(done)
	tick, stop := s.cfg.heartbeatTick(s.cfg.Heartbeat)
	defer stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-cs.dropped:
			return
		case <-tick:
		}
		pctx, cancel := context.WithTimeout(ctx, s.cfg.Heartbeat)
		err := s.socket.Ping(pctx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			select {
			case <-cs.dropped:
				// The connection is already down; the teardown owns the
				// socket now.
				return
			default:
			}
			s.logger.Warn("homeconnect.heartbeat", slog.String("err", err.Error()))
			_ = s.socket.Close()
			return
		}
	}
}

func (s *Session) dispatch(msg *Message, cs *connState) {
	if msg.Action == ActionResponse {
		cs.unanswered.Store(0)
		if p, ok := s.takePending(msg.MsgID); ok {
			p.deliver(msg)
			return
		}
	}
	if msg.Resource == "/ei/initialValues" && msg.Action == ActionPost {
		select {
		case cs.initCh <- msg:
		default:
		}
		return
	}
	s.notifyMu.RLock()
	h := s.notifyHandler
	s.notifyMu.RUnlock()
	if h != nil {
		h(msg)
	}
}

func (s *Session) takePending(msgID int) (pendingRequest, bool) {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	p, ok := s.pending[msgID]
	if ok {
		delete(s.pending, msgID)
	}
	return p, ok
}

// pendingRequest is a request that waits for its answer.
type pendingRequest struct {
	ch chan *Message
	// apply, when set, gets a successful answer on the receive loop: after
	// every message that arrived before it and before every later one.
	apply func(*Message)
}

// deliver hands the answer to apply and then to the waiting request, which
// is released even when apply panics (safeDispatch recovers that).
func (p pendingRequest) deliver(msg *Message) {
	defer func() { p.ch <- msg }()
	if p.apply != nil && codeError(msg) == nil {
		p.apply(msg)
	}
}

func (s *Session) failPending(err error) {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	for id, p := range s.pending {
		close(p.ch)
		delete(s.pending, id)
	}
	_ = err
}

// initialValuesData is the client identity sent in the /ei/initialValues
// RESPONSE (docs/01-protocol.md §6.2). Field order is part of the wire
// format.
type initialValuesData struct {
	DeviceType any    `json:"deviceType"`
	DeviceName string `json:"deviceName"`
	DeviceID   string `json:"deviceID"`
}

// handshake runs the exact sequence from docs/01-protocol.md §6.
func (s *Session) handshake(ctx context.Context, cs *connState) error {
	// 1. Await the device-initiated /ei/initialValues.
	var initMsg *Message
	select {
	case initMsg = <-cs.initCh:
	case err := <-cs.recvErr:
		return fmt.Errorf("homeconnect: handshake await initialValues: %w", err)
	case <-time.After(s.cfg.HandshakeTimeout):
		return ErrHandshakeTimeout
	case <-ctx.Done():
		return ctx.Err()
	}

	s.mu.Lock()
	s.sID = initMsg.SID
	s.lastMsgID = firstInt(initMsg.Data, "edMsgID")
	eiVersion := initMsg.Version
	s.mu.Unlock()

	// 2. RESPONSE to initialValues, reusing the server msgID.
	deviceType := any("Application")
	if eiVersion == 1 {
		deviceType = 2
	}
	// The key order deviceType, deviceName, deviceID is fixed: some
	// firmwares parse this payload positionally and answer every later
	// request with 403 otherwise (#64).
	data, err := json.Marshal([]initialValuesData{{
		DeviceType: deviceType,
		DeviceName: s.cfg.AppName,
		DeviceID:   s.appID(),
	}})
	if err != nil {
		return fmt.Errorf("homeconnect: encode initialValues response: %w", err)
	}
	resp := &Message{
		SID:         initMsg.SID,
		MsgID:       initMsg.MsgID,
		Resource:    "/ei/initialValues",
		Version:     eiVersion,
		Action:      ActionResponse,
		orderedData: data,
	}
	if err := s.send(ctx, resp); err != nil {
		return fmt.Errorf("homeconnect: send initialValues response: %w", err)
	}

	// 3. GET /ci/services.
	servicesResp, err := s.sendSync(ctx, &Message{Resource: "/ci/services", Version: 1, Action: ActionGet})
	if err != nil {
		return fmt.Errorf("homeconnect: get services: %w", err)
	}
	s.storeServices(servicesResp)

	ciVersion, _ := s.ServiceVersion("ci")

	// 4. ci < 3: authentication + info.
	if ciVersion < 3 {
		nonce, nerr := randomNonce()
		if nerr != nil {
			return nerr
		}
		if _, aerr := s.sendSync(ctx, &Message{
			Resource: "/ci/authentication", Version: ciVersion, Action: ActionGet,
			Data: []map[string]any{{"nonce": nonce}},
		}); aerr != nil {
			return fmt.Errorf("homeconnect: authentication: %w", aerr)
		}
		// /ci/info errors are tolerated.
		if _, ierr := s.sendSync(ctx, &Message{Resource: "/ci/info", Action: ActionGet}); ierr != nil {
			s.logger.Debug("homeconnect.ci_info", slog.String("err", ierr.Error()))
		}
	}

	// 5. iz/info if present.
	if _, ok := s.ServiceVersion("iz"); ok {
		if _, ierr := s.sendSync(ctx, &Message{Resource: "/iz/info", Action: ActionGet}); ierr != nil {
			s.logger.Debug("homeconnect.iz_info", slog.String("err", ierr.Error()))
		}
	}

	// 6. ei v2: deviceReady (fire-and-forget).
	if eiVersion == 2 {
		if err := s.send(ctx, &Message{Resource: "/ei/deviceReady", Version: eiVersion, Action: ActionNotify}); err != nil {
			s.logger.Debug("homeconnect.device_ready", slog.String("err", err.Error()))
		}
	}

	// 7. ni/info if present.
	if _, ok := s.ServiceVersion("ni"); ok {
		if _, ierr := s.sendSync(ctx, &Message{Resource: "/ni/info", Action: ActionGet}); ierr != nil {
			s.logger.Debug("homeconnect.ni_info", slog.String("err", ierr.Error()))
		}
	}
	return nil
}

// PostConnectInit asks for the description changes and the mandatory values.
// apply gets each answer on the receive loop, so a change the appliance
// reports right after an answer is applied after it. A 500 is tolerated
// (docs/01 §6.3): the connection stays up, and the query is repeated in the
// background, because until it is answered the values are those from before.
func (s *Session) PostConnectInit(ctx context.Context, apply func(*Message)) error {
	for _, resource := range []string{"/ro/allDescriptionChanges", "/ro/allMandatoryValues"} {
		_, err := s.sendSyncApply(ctx, &Message{Resource: resource, Action: ActionGet}, apply)
		if err == nil {
			continue
		}
		if !tolerableInit(err) {
			return exchangeErr(ctx, err)
		}
		s.logger.Warn("homeconnect."+strings.TrimPrefix(resource, "/ro/"), slog.String("err", err.Error()),
			slog.String("note", "asked again until the appliance answers"))
		if cs := s.current(); cs != nil {
			cs.repeats.Go(func() { s.repeatQuery(cs, resource, apply) })
		}
	}
	return nil
}

// repeatQuery asks for resource until the appliance answers, cs ends or
// [queryRetries] are used up.
func (s *Session) repeatQuery(cs *connState, resource string, apply func(*Message)) {
	name := "homeconnect." + strings.TrimPrefix(resource, "/ro/")
	pause := queryRetryFirst
	for range queryRetries {
		select {
		case <-cs.ctx.Done():
			return
		case <-time.After(pause):
		}
		_, err := s.sendSyncApply(cs.ctx, &Message{Resource: resource, Action: ActionGet}, apply)
		if err == nil {
			s.logger.Info(name, slog.String("note", "answered now"))
			return
		}
		s.logger.Debug(name, slog.String("err", err.Error()))
		pause = min(2*pause, queryRetryMax)
	}
	if cs.ctx.Err() == nil {
		s.logger.Error(name, slog.String("consequence",
			"the appliance refused the query every time; its values may be older than the connection until each one changes"))
	}
}

// tolerableInit reports whether a post-init error should be logged and
// swallowed rather than failing the connection (500 InternalServerError).
func tolerableInit(err error) bool {
	var ce *CodeResponseError
	return errors.As(err, &ce) && ce.Code >= 500
}

// WriteValues issues a POST /ro/values with the given data items and
// returns the correlated response (docs/01-protocol.md §7).
func (s *Session) WriteValues(ctx context.Context, data []map[string]any) (*Message, error) {
	return s.SendRaw(ctx, &Message{Resource: "/ro/values", Action: ActionPost, Data: data})
}

// SendRaw issues an arbitrary request and returns the correlated response;
// the program-start paths of Appliance use it. Until the handshake is complete
// it is refused like a request without a connection: the session has no message
// numbers of its own before that.
func (s *Session) SendRaw(ctx context.Context, m *Message) (*Message, error) {
	if s.current() == nil {
		return nil, cryptoErrf(reasonNotConnected)
	}
	return s.sendSync(ctx, m)
}

// send resolves defaults for zero-valued fields and writes the message.
func (s *Session) send(ctx context.Context, m *Message) error {
	s.resolveDefaults(m, true)
	b, err := m.Encode()
	if err != nil {
		return err
	}
	return s.socket.Send(ctx, string(b))
}

// sendSync sends a request and waits for the correlated RESPONSE, applying
// the send timeout. A non-nil response code becomes a *CodeResponseError.
func (s *Session) sendSync(ctx context.Context, m *Message) (resp *Message, err error) {
	return s.sendSyncApply(ctx, m, nil)
}

// sendSyncApply is sendSync for an answer that carries values: apply gets it
// on the receive loop, in the order of arrival, and has returned when
// sendSyncApply does.
func (s *Session) sendSyncApply(ctx context.Context, m *Message, apply func(*Message)) (resp *Message, err error) {
	s.resolveDefaults(m, true)
	cs := s.current()
	if rec := diagreport.FromContext(ctx); rec != nil {
		start := time.Now()
		defer func() { rec.Message(exchange(m, resp, err, start)) }()
	}
	ch := make(chan *Message, 1)
	s.pendingMu.Lock()
	s.pending[m.MsgID] = pendingRequest{ch: ch, apply: apply}
	s.pendingMu.Unlock()
	defer func() {
		s.pendingMu.Lock()
		delete(s.pending, m.MsgID)
		s.pendingMu.Unlock()
	}()

	b, err := m.Encode()
	if err != nil {
		return nil, err
	}
	if err := s.socket.Send(ctx, string(b)); err != nil {
		return nil, err
	}

	select {
	case r, ok := <-ch:
		resp = r
		if !ok {
			return nil, ErrConnectionClosed
		}
		if cerr := codeError(resp); cerr != nil {
			return resp, cerr
		}
		return resp, nil
	case <-time.After(s.cfg.SendTimeout):
		s.noteUnanswered(cs)
		return nil, fmt.Errorf("%w for %s (msgID %d)", ErrResponseTimeout, m.Resource, m.MsgID)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// resolveDefaults fills version/sID/msgID for zero-valued fields
// (docs/01 §6.4). assignMsgID controls whether a fresh, monotonic msgID is
// allocated when one is not already set.
func (s *Session) resolveDefaults(m *Message, assignMsgID bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m.Version == 0 {
		if v, ok := s.serviceVersions[serviceKey(m.Resource)]; ok {
			m.Version = v
		} else {
			m.Version = 1
		}
	}
	if m.SID == 0 {
		m.SID = s.sID
	}
	if m.MsgID == 0 && assignMsgID {
		m.MsgID = s.lastMsgID
		s.lastMsgID++
	}
}

func (s *Session) storeServices(resp *Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, item := range resp.Data {
		name, _ := item["service"].(string)
		if name == "" {
			continue
		}
		version := 1
		if v, ok := item["version"]; ok {
			version = anyToInt(v)
		}
		s.serviceVersions[name] = version
	}
}

func (s *Session) appID() string {
	if s.cfg.AppID != "" {
		return s.cfg.AppID
	}
	id, err := randomHexID()
	if err != nil {
		return "0000000000000000"
	}
	return id
}

// serviceKey extracts the 2-char service key from a resource path
// ("/ci/services" -> "ci").
func serviceKey(resource string) string {
	r := strings.TrimPrefix(resource, "/")
	if len(r) >= 2 {
		return r[:2]
	}
	return r
}

func firstInt(data []map[string]any, key string) int {
	if len(data) == 0 {
		return 0
	}
	return anyToInt(data[0][key])
}

func anyToInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case string:
		return coerceInt([]byte(n))
	default:
		return 0
	}
}

func randomNonce() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("homeconnect: nonce: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func randomHexID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	const hexdigits = "0123456789ABCDEF"
	out := make([]byte, 16)
	for i, b := range buf {
		out[i*2] = hexdigits[b>>4]
		out[i*2+1] = hexdigits[b&0x0F]
	}
	return string(out), nil
}
