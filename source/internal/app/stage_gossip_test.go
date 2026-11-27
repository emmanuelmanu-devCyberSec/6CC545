package app

import (
	"errors"
	"testing"
	"time"

	"example.edu/6cc545/cw1/internal/membership"
	"example.edu/6cc545/cw1/internal/model"
	"example.edu/6cc545/cw1/internal/state"
)

func TestExpiredMembershipMarksRegisteredPeerOffline(t *testing.T) {
	const ttl = time.Second
	table, err := membership.New(8, ttl)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	announcement := membership.Announcement{
		ID:          "node-b",
		Address:     "https://node-b:9444",
		GRPCAddress: "node-b:9443",
		Incarnation: 1,
		Sequence:    1,
	}
	if err := table.Accept(announcement, "node-b", now); err != nil {
		t.Fatal(err)
	}

	registry := state.NewRegistry()
	if err := registry.Upsert(model.Peer{
		ID:          "node-b",
		HTTPAddress: announcement.Address,
		GRPCAddress: announcement.GRPCAddress,
		Status:      "online",
	}); err != nil {
		t.Fatal(err)
	}

	if err := expireRegisteredPeers(table, registry, now.Add(ttl+time.Nanosecond)); err != nil {
		t.Fatal(err)
	}
	peer, err := registry.Get("node-b")
	if err != nil {
		t.Fatal(err)
	}
	if peer.Status != "offline" {
		t.Fatalf("expired peer status = %q, want offline", peer.Status)
	}
	if len(table.Snapshot()) != 0 {
		t.Fatal("expired peer remained in live membership")
	}
	if err := table.Accept(announcement, "node-b", now.Add(ttl+time.Second)); !errors.Is(err, membership.ErrReplay) {
		t.Fatalf("expired announcement replay error = %v, want ErrReplay", err)
	}
}
