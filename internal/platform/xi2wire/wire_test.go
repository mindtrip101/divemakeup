package xi2wire

import "testing"

func TestEncodeDecodeRoundTripAndNameTruncation(t *testing.T) {
	ev := Event{
		Type:   TypeKey,
		Seq:    7,
		MonoNS: 99,
		Source: 12,
		Detail: 66,
		DX:     -2,
		DY:     1,
		Flags:  FlagLockKey | FlagXTest,
		Use:    UseXTestKeyboard,
		Edge:   EdgePress,
		Name:   "Virtual core XTEST keyboard extra",
	}
	buf := Encode(ev)
	if len(buf) != EventSize {
		t.Fatalf("size %d", len(buf))
	}
	got, err := Decode(buf)
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != ev.Type || got.Seq != 7 || got.Source != 12 || got.Detail != 66 || got.DX != -2 || got.DY != 1 {
		t.Fatalf("%+v", got)
	}
	if got.Flags != ev.Flags || got.Edge != EdgePress || got.Use != UseXTestKeyboard {
		t.Fatalf("flags/use %+v", got)
	}
	if len(got.Name) != 31 || got.Name != ev.Name[:31] {
		t.Fatalf("name %q", got.Name)
	}
	if _, err := Decode(buf[:10]); err == nil {
		t.Fatal("short frame must fail")
	}
}

func TestFaultReasonHasNoDetailPayload(t *testing.T) {
	if got := FaultReason(FaultDisconnect); got != "xi2_disconnect" {
		t.Fatal(got)
	}
	if got := FaultReason(999); got != "xi2_fault" {
		t.Fatal(got)
	}
}
