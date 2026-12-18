// Package xi2wire is the fixed-size framing between dive-xi2 and the broker-side runner.
// Native X event layouts stay in the C helper. This package never decodes keysyms into text.
package xi2wire

import (
	"encoding/binary"
	"errors"
)

const (
	// EventSize is the fixed little-endian frame. Offsets are shared with native/linux/dive-xi2/main.c.
	EventSize = 96

	Version = 1

	TypeHeartbeat uint32 = 1
	TypeKey       uint32 = 2
	TypeButton    uint32 = 3
	TypeMotion    uint32 = 4
	TypeHierarchy uint32 = 5
	TypeDevice    uint32 = 6
	TypeFault     uint32 = 7
	TypeReady     uint32 = 8

	EdgePress   uint32 = 1
	EdgeRelease uint32 = 2
	EdgeMotion  uint32 = 3
	EdgeChange  uint32 = 4

	FlagXTest   uint32 = 1 << 0
	FlagLockKey uint32 = 1 << 1
	FlagRepeat  uint32 = 1 << 2
	FlagEscape  uint32 = 1 << 3
	FlagScroll  uint32 = 1 << 4
	FlagTouch   uint32 = 1 << 5

	UseMasterKeyboard uint32 = 1
	UseMasterPointer  uint32 = 2
	UseSlaveKeyboard  uint32 = 3
	UseSlavePointer   uint32 = 4
	UseXTestKeyboard  uint32 = 5
	UseXTestPointer   uint32 = 6
	UseFloating       uint32 = 7

	// Fault codes. The helper never sends a decoded key or a path.
	FaultDisplay    uint32 = 1
	FaultXIVersion  uint32 = 2
	FaultSelect     uint32 = 3
	FaultDisconnect uint32 = 4
	FaultWrite      uint32 = 5
	FaultKeymap     uint32 = 6
	FaultOverflow   uint32 = 7
)

// Event is one helper frame. Name is set only on device snapshots and is truncated to 31 bytes.
type Event struct {
	Version uint32
	Type    uint32
	Seq     uint64
	MonoNS  uint64
	Source  uint32
	Detail  uint32
	DX      int32
	DY      int32
	Flags   uint32
	Use     uint32
	Edge    uint32
	Name    string
}

var ErrShortFrame = errors.New("xi2wire: short frame")

// Encode writes a 96-byte little-endian frame.
func Encode(ev Event) []byte {
	buf := make([]byte, EventSize)
	if ev.Version == 0 {
		ev.Version = Version
	}
	binary.LittleEndian.PutUint32(buf[0:4], ev.Version)
	binary.LittleEndian.PutUint32(buf[4:8], ev.Type)
	binary.LittleEndian.PutUint64(buf[8:16], ev.Seq)
	binary.LittleEndian.PutUint64(buf[16:24], ev.MonoNS)
	binary.LittleEndian.PutUint32(buf[24:28], ev.Source)
	binary.LittleEndian.PutUint32(buf[28:32], ev.Detail)
	binary.LittleEndian.PutUint32(buf[32:36], uint32(ev.DX))
	binary.LittleEndian.PutUint32(buf[36:40], uint32(ev.DY))
	binary.LittleEndian.PutUint32(buf[40:44], ev.Flags)
	binary.LittleEndian.PutUint32(buf[44:48], ev.Use)
	binary.LittleEndian.PutUint32(buf[48:52], ev.Edge)
	name := ev.Name
	if len(name) > 31 {
		name = name[:31]
	}
	copy(buf[56:88], name)
	return buf
}

// Decode parses one frame. It rejects a short buffer and a version other than Version.
func Decode(buf []byte) (Event, error) {
	if len(buf) < EventSize {
		return Event{}, ErrShortFrame
	}
	ev := Event{
		Version: binary.LittleEndian.Uint32(buf[0:4]),
		Type:    binary.LittleEndian.Uint32(buf[4:8]),
		Seq:     binary.LittleEndian.Uint64(buf[8:16]),
		MonoNS:  binary.LittleEndian.Uint64(buf[16:24]),
		Source:  binary.LittleEndian.Uint32(buf[24:28]),
		Detail:  binary.LittleEndian.Uint32(buf[28:32]),
		DX:      int32(binary.LittleEndian.Uint32(buf[32:36])),
		DY:      int32(binary.LittleEndian.Uint32(buf[36:40])),
		Flags:   binary.LittleEndian.Uint32(buf[40:44]),
		Use:     binary.LittleEndian.Uint32(buf[44:48]),
		Edge:    binary.LittleEndian.Uint32(buf[48:52]),
	}
	if ev.Version != Version {
		return Event{}, errors.New("xi2wire: unexpected frame version")
	}
	raw := buf[56:88]
	n := 0
	for n < len(raw) && raw[n] != 0 {
		n++
	}
	ev.Name = string(raw[:n])
	return ev, nil
}

// FaultReason maps a helper fault code to a bounded reason. Unknown codes stay generic.
func FaultReason(detail uint32) string {
	switch detail {
	case FaultDisplay:
		return "xi2_display"
	case FaultXIVersion:
		return "xi2_version"
	case FaultSelect:
		return "xi2_select"
	case FaultDisconnect:
		return "xi2_disconnect"
	case FaultWrite:
		return "xi2_write"
	case FaultKeymap:
		return "xi2_keymap"
	case FaultOverflow:
		return "xi2_overflow"
	default:
		return "xi2_fault"
	}
}
