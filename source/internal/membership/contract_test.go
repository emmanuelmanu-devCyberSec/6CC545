//go:build acceptance

package membership

import (
"errors"
"os"
"path/filepath"
"testing"
"time"
)

func TestMembershipReplayExpiryRestart(t *testing.T) {
	x, _ := New(8, 3*time.Second)
	now := time.Unix(1800000000, 0)
	a := Announcement{ID: "node-b", Address: "https://node-b:9444", Incarnation: 1, Sequence: 1}
	if e := x.Accept(a, "node-b", now); e != nil {
		t.Fatal(e)
	}
	if e := x.Accept(a, "node-b", now.Add(2*time.Second)); !errors.Is(e, ErrReplay) {
		t.Fatalf("replay: %v", e)
	}
	expired := x.Expire(now.Add(3 * time.Second))
	if len(expired) != 1 || expired[0] != "node-b" || len(x.Snapshot()) != 0 {
		t.Fatalf("replay refreshed liveness: %v", expired)
	}
	if e := x.Accept(a, "node-b", now.Add(4*time.Second)); !errors.Is(e, ErrReplay) {
		t.Fatalf("expired replay: %v", e)
	}
	a.Incarnation = 2
	a.Sequence = 1
	if e := x.Accept(a, "node-b", now.Add(4*time.Second)); e != nil {
		t.Fatalf("new incarnation: %v", e)
	}
	saved := x.Watermarks()
	y, _ := New(8, 3*time.Second)
	if e := y.Restore(saved); e != nil {
		t.Fatal(e)
	}
	if len(y.Snapshot()) != 0 {
		t.Fatal("restore invented liveness")
	}
	if e := y.Accept(a, "node-b", now.Add(5*time.Second)); !errors.Is(e, ErrReplay) {
		t.Fatalf("restart lost watermark: %v", e)
	}
}

func TestIdentityAndCapacity(t *testing.T) {
	x, _ := New(1, time.Second)
	now := time.Now()
	a := Announcement{ID: "node-b", Address: "https://node-b:9444", Incarnation: 1, Sequence: 1}
	if e := x.Accept(a, "node-c", now); !errors.Is(e, ErrIdentity) {
		t.Fatalf("identity mismatch: %v", e)
	}
	if e := x.Accept(a, "node-b", now); e != nil {
		t.Fatal(e)
	}
	a.ID = "node-c"
	a.Address = "https://node-c:9444"
	if e := x.Accept(a, "node-c", now); !errors.Is(e, ErrCapacity) {
		t.Fatalf("capacity: %v", e)
	}
}

func TestSequenceAndInvalidInput(t *testing.T) {
	table, err := New(8, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1800000000, 0)

	peer := Announcement{
		ID:          "node-b",
		Address:     "https://node-b:9444",
		Incarnation: 1,
		Sequence:    1,
	}

	if err := table.Accept(peer, "node-b", now); err != nil {
		t.Fatalf("first announcement failed: %v", err)
	}

	peer.Sequence = 2
	if err := table.Accept(peer, "node-b", now.Add(time.Second)); err != nil {
		t.Fatalf("newer announcement was rejected: %v", err)
	}

	peer.Sequence = 1
	if err := table.Accept(peer, "node-b", now.Add(2*time.Second)); !errors.Is(err, ErrReplay) {
		t.Fatalf("expected older announcement to be rejected, got: %v", err)
	}

	peer.Sequence = 3
	peer.Address = "http://node-b:9444"

	if err := table.Accept(peer, "node-b", now.Add(2*time.Second)); err == nil {
		t.Fatal("announcement with an invalid address was accepted")
	}

	saved := table.Watermarks()
	if saved["node-b"] != [2]uint64{1, 2} {
		t.Fatalf("watermark changed after rejected announcement: %v", saved["node-b"])
	}
}

func TestPersistentWatermarksSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "membership", "watermarks.json")

	table, err := OpenPersistent(8, 3*time.Second, path)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1800000000, 0)
	announcement := Announcement{
		ID:          "node-b",
		Address:     "https://node-b:9444",
		Incarnation: 2,
		Sequence:    1,
	}

	if err := table.Accept(announcement, "node-b", now); err != nil {
		t.Fatalf("accept announcement: %v", err)
	}

	restarted, err := OpenPersistent(8, 3*time.Second, path)
	if err != nil {
		t.Fatalf("restore after restart: %v", err)
	}

	if len(restarted.Snapshot()) != 0 {
		t.Fatal("restored peer should not be considered live")
	}

	if err := restarted.Accept(announcement, "node-b", now.Add(time.Second)); !errors.Is(err, ErrReplay) {
		t.Fatalf("replayed announcement error = %v, want ErrReplay", err)
	}

	want := [2]uint64{2, 1}
	if got := restarted.Watermarks()["node-b"]; got != want {
		t.Fatalf("restored watermark = %v, want %v", got, want)
	}
}

func TestLocalIncarnationIncrementsBeforeStartup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "membership", "watermarks.json")

	first, err := OpenPersistent(8, 3*time.Second, path)
	if err != nil {
		t.Fatal(err)
	}

	if got := first.Incarnation(); got != 1 {
		t.Fatalf("first incarnation = %d, want 1", got)
	}

	second, err := OpenPersistent(8, 3*time.Second, path)
	if err != nil {
		t.Fatal(err)
	}

	if got := second.Incarnation(); got != 2 {
		t.Fatalf("second incarnation = %d, want 2", got)
	}

	third, err := OpenPersistent(8, 3*time.Second, path)
	if err != nil {
		t.Fatal(err)
	}

	if got := third.Incarnation(); got != 3 {
		t.Fatalf("third incarnation = %d, want 3", got)
	}
}

func TestPersistentStartupFailsClosedForMissingCounter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "membership", "watermarks.json")

	if _, err := OpenPersistent(8, 3*time.Second, path); err != nil {
		t.Fatal(err)
	}

	counterPath := filepath.Join(filepath.Dir(path), "incarnation.json")

	if err := os.Remove(counterPath); err != nil {
		t.Fatal(err)
	}

	if _, err := OpenPersistent(8, 3*time.Second, path); err == nil {
		t.Fatal("startup accepted a missing incarnation counter")
	}
}

func TestPersistentStartupFailsClosedForCorruptCounter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "membership", "watermarks.json")

	if _, err := OpenPersistent(8, 3*time.Second, path); err != nil {
		t.Fatal(err)
	}

	counterPath := filepath.Join(filepath.Dir(path), "incarnation.json")

	if err := os.WriteFile(counterPath, []byte("not-json"), 0600); err != nil {
		t.Fatal(err)
	}

	if _, err := OpenPersistent(8, 3*time.Second, path); err == nil {
		t.Fatal("startup accepted a corrupt incarnation counter")
	}
}

