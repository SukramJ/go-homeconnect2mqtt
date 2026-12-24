# An example profile

The two XML files of an appliance that does not exist, a toaster with
twelve features. They are written for the tests of `internal/profile`
(`parser_test.go`) and have each kind of element at least once, a list within a list, an
enumeration and a subset of it. [`02-data-model.md`](02-data-model.md) explains
the elements. A real profile has several hundred features.

---

## 1. DeviceDescription

```xml
<?xml version="1.0" encoding="UTF-8"?>
<device>
  <description>
    <brand>Muster</brand><type>Toaster</type><model>T-800</model>
    <revision>3</revision><version>7</version>
  </description>
  <enumerationTypeList>
    <enumerationType enid="0A01">
      <enumeration value="0"/><enumeration value="1"/>
      <enumeration value="5"/><enumeration value="9"/>
    </enumerationType>
    <enumerationType enid="0A02" subsetOf="0A01">
      <enumeration value="5"/><enumeration value="9"/>
    </enumerationType>
  </enumerationTypeList>
  <programGroup uid="0100">
    <program uid="0110" available="true" execution="startOnly">
      <option refUID="0210" access="read" available="true" default="false" liveUpdate="true"/>
      <option refUID="0211" access="readWrite" available="true" default="true" liveUpdate="false"/>
    </program>
  </programGroup>
  <optionList uid="0200" access="readWrite">
    <option uid="0210" refCID="10" refDID="82" access="read" available="true"/>
    <option uid="0211" refCID="11" refDID="A0" access="readWrite" available="true" min="5" max="95" stepSize="5" default="50"/>
  </optionList>
  <settingList uid="0300" access="readWrite">
    <settingList uid="0310" access="readWrite">
      <setting uid="0311" refCID="01" refDID="00" access="readWrite" available="false" initValue="true"/>
    </settingList>
    <setting uid="0312" refCID="03" refDID="80" enumerationType="0A02" access="readWrite" available="true"/>
  </settingList>
  <statusList uid="0400" access="read">
    <status uid="0410" refCID="03" refDID="80" enumerationType="0A01" access="read" available="true"/>
    <statusList uid="0420" access="read">
      <status uid="0421" refCID="07" refDID="A5" access="read" available="true"/>
    </statusList>
  </statusList>
  <commandList uid="0500" access="writeOnly">
    <command uid="0510" refCID="01" refDID="00" access="writeOnly" available="true"/>
  </commandList>
  <eventList uid="0600">
    <event uid="0610" refCID="03" refDID="80" enumerationType="0A03" level="warning" handling="decision"/>
  </eventList>
  <selectedProgram uid="0700" access="readWrite" fullOptionSet="true"/>
  <activeProgram uid="0701" access="read" validate="false"/>
  <protectionPort uid="0702" access="read" available="false"/>
</device>
```

---

## 2. FeatureMapping

```xml
<?xml version="1.0" encoding="UTF-8"?>
<featureMappingFile>
  <featureDescription>
    <feature refUID="0110">Muster.Toaster.Program.Bagel</feature>
    <feature refUID="0210">Muster.Toaster.Option.TimeLeft</feature>
    <feature refUID="0211">Muster.Toaster.Option.Browning</feature>
    <feature refUID="0311">Muster.Toaster.Setting.CrumbTrayLight</feature>
    <feature refUID="0312">Muster.Toaster.Setting.LiftHeight</feature>
    <feature refUID="0410">Muster.Toaster.Status.Lift</feature>
    <feature refUID="0421">Muster.Toaster.Status.SlotTemperature</feature>
    <feature refUID="0510">Muster.Toaster.Command.Eject</feature>
    <feature refUID="0610">Muster.Toaster.Event.CrumbTrayFull</feature>
    <feature refUID="0700">Muster.Toaster.Root.Chosen</feature>
    <feature refUID="0701">Muster.Toaster.Root.Running</feature>
    <feature refUID="0702">Muster.Toaster.Root.Port</feature>
  </featureDescription>
  <enumDescriptionList>
    <enumDescription refENID="0A01" enumKey="Lift">
      <enumMember refValue="0">Down</enumMember>
      <enumMember refValue="1">Jammed</enumMember>
      <enumMember refValue="5">Up</enumMember>
      <enumMember refValue="9">Raised</enumMember>
    </enumDescription>
    <enumDescription refENID="0A03" enumKey="TrayState">
      <enumMember refValue="0">Fine</enumMember>
      <enumMember refValue="3">Full</enumMember>
    </enumDescription>
  </enumDescriptionList>
  <errorDescription>
    <error refEID="0E07">Muster.Toaster.Error.SlotBlocked</error>
  </errorDescription>
</featureMappingFile>
```

---

## 3. What becomes of it

| `uid` | Result |
|---|---|
| `0311` | the setting `CrumbTrayLight`: `Boolean` by `refCID` 01, writable by `access`, but not available |
| `0312` | the setting `LiftHeight`: an enumeration of `Up` and `Raised`, the subset `0A02` with the names of `0A01` |
| `0211` | the option `Browning`: `Float` in percent by `refCID` 11 (17), 5 to 95 in steps of 5 |
| `0410`, `0421` | two states; the second is a temperature by `refCID` 07, and its list within the list makes no difference |
| `0110` | the program `Bagel`, which may only be started, with two options |
| `0700`, `0701` | the chosen and the running program, with `Bagel` as the name of `0110` |
