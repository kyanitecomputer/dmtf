// SPDX-License-Identifier: Apache-2.0 OR MIT
// Copyright (c) The Kyanite Authors

package platform

import "fmt"

// StateSet identifies the meaning of the states of a state sensor (DSP0249
// 1.4.0). In every state set 0 means that the state is unknown.
type StateSet uint16

// Boot related state sets (DSP0249 Table 7).
const (
	StateSetBootErrorStatus StateSet = 195 // BootError
	StateSetBootProgress    StateSet = 196 // BootProgress
	StateSetPOSTErrors      StateSet = 198 // POSTError
)

// BootProgress is a state of [StateSetBootProgress].
type BootProgress uint8

// Boot progress states.
const (
	BootNotActive            BootProgress = 1
	BootCompleted            BootProgress = 2
	BootMemory               BootProgress = 3
	BootHardDisk             BootProgress = 4
	BootSecondaryProcessors  BootProgress = 5
	BootUserAuthentication   BootProgress = 6
	BootUserSetup            BootProgress = 7
	BootUSB                  BootProgress = 8
	BootPCI                  BootProgress = 9
	BootOptionROM            BootProgress = 10
	BootVideo                BootProgress = 11
	BootCache                BootProgress = 12
	BootSMBus                BootProgress = 13
	BootKeyboardController   BootProgress = 14
	BootManagementController BootProgress = 15
	BootDockingAttachment    BootProgress = 16
	BootDockingEnable        BootProgress = 17
	BootDockingEjection      BootProgress = 18
	BootDockingDisable       BootProgress = 19
	BootOSWakeUpVector       BootProgress = 20
	BootOSStart              BootProgress = 21
	BootBaseboard            BootProgress = 22
	BootFloppy               BootProgress = 23
	BootKeyboardTest         BootProgress = 24
	BootPointingDeviceTest   BootProgress = 25
	BootPrimaryProcessor     BootProgress = 26
)

var bootProgressNames = [...]string{
	"unknown",
	"boot not active",
	"boot completed",
	"memory initialization",
	"hard-disk initialization",
	"secondary processor initialization",
	"user authentication",
	"user-initiated system setup",
	"USB resource configuration",
	"PCI resource configuration",
	"option ROM initialization",
	"video initialization",
	"cache initialization",
	"SMBus initialization",
	"keyboard controller initialization",
	"management controller initialization",
	"docking station attachment",
	"enabling docking station",
	"docking station ejection",
	"disabling docking station",
	"calling operating system wake-up vector",
	"starting operating system boot process",
	"baseboard initialization",
	"floppy initialization",
	"keyboard test",
	"pointing device test",
	"primary processor initialization",
}

// String returns a description of the state, or an undefined one in decimal.
func (s BootProgress) String() string {
	if int(s) < len(bootProgressNames) {
		return bootProgressNames[s]
	}
	return fmt.Sprintf("BootProgress(%d)", uint8(s))
}

// BootError is a state of [StateSetBootErrorStatus].
type BootError uint8

// Boot error states.
const (
	BootNoError             BootError = 1
	BootNoMedia             BootError = 2
	BootInvalidSector       BootError = 3
	BootSourceTimeout       BootError = 4
	BootRemoteMediaNotFound BootError = 5
)

var bootErrorNames = [...]string{
	"unknown",
	"no boot error",
	"no bootable media",
	"invalid boot sector",
	"timeout for boot selection",
	"remote media server not found",
}

// String returns a description of the state, or an undefined one in decimal.
func (s BootError) String() string {
	if int(s) < len(bootErrorNames) {
		return bootErrorNames[s]
	}
	return fmt.Sprintf("BootError(%d)", uint8(s))
}

// POSTError is a state of [StateSetPOSTErrors].
type POSTError uint8

// POST error states.
const (
	POSTNoError            POSTError = 1
	POSTNoMemory           POSTError = 2
	POSTNoUsableMemory     POSTError = 3
	POSTHardDisk           POSTError = 4
	POSTSystemBoard        POSTError = 5
	POSTDiskette           POSTError = 6
	POSTHardDiskController POSTError = 7
	POSTKeyboard           POSTError = 8
	POSTNoRemovableMedia   POSTError = 9
	POSTVideoController    POSTError = 10
	POSTNoVideoDevice      POSTError = 11
	POSTFirmwareCorrupted  POSTError = 12
	POSTCPUVoltageMismatch POSTError = 13
	POSTCPUSpeedMismatch   POSTError = 14
	POSTProcessorSelfTest  POSTError = 15
)

var postErrorNames = [...]string{
	"unknown",
	"no POST error",
	"no system memory installed",
	"no usable system memory",
	"hard-disk device failure",
	"system board failure",
	"diskette subsystem failure",
	"hard-disk controller failure",
	"keyboard failure",
	"removable boot media not found",
	"video controller failure",
	"no video device detected",
	"firmware ROM corruption",
	"CPU voltage mismatch",
	"CPU speed matching failure",
	"processor self-test failure",
}

// String returns a description of the state, or an undefined one in decimal.
func (s POSTError) String() string {
	if int(s) < len(postErrorNames) {
		return postErrorNames[s]
	}
	return fmt.Sprintf("POSTError(%d)", uint8(s))
}
