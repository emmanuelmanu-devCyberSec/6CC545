//go:build acceptance

package syncstate

import (
	"errors"
	"testing"
)

func TestPlanDownloadsWinnersOnly(t *testing.T) {
	local := []Versioned{v(1, "node-a", "a")}
	remote := []Versioned{v(2, "node-b", "b")}

	p, err := Plan(local, remote)
	if err != nil || len(p) != 1 || p[0] != remote[0] {
		t.Fatalf("plan %v %v", p, err)
	}

	if local[0].Version != 1 {
		t.Fatal("plan mutated input")
	}

	p, err = Plan(remote, remote)
	if err != nil || len(p) != 0 {
		t.Fatalf("identical copy planned %v %v", p, err)
	}
}

func TestPlanRejectsDuplicateNames(t *testing.T) {
	remote := []Versioned{
		v(1, "node-a", "a"),
		v(2, "node-b", "b"),
	}

	if _, err := Plan(nil, remote); err == nil {
		t.Fatal("duplicate remote names accepted")
	}
}

func TestPlanRejectsDuplicateLocalNames(t *testing.T) {
	local := []Versioned{
		v(1, "node-a", "a"),
		v(2, "node-b", "b"),
	}

	if _, err := Plan(local, nil); err == nil {
		t.Fatal("duplicate local names accepted")
	}
}

func TestPlanHandlesBothMergeDirectionsAndArrivalOrders(t *testing.T) {
	localA := v(1, "node-a", "a")
	localB := v(3, "node-b", "b")
	localB.Name = "b.txt"

	remoteA := v(2, "node-c", "c")
	remoteB := v(2, "node-d", "d")
	remoteB.Name = "b.txt"

	remoteC := v(1, "node-e", "e")
	remoteC.Name = "c.txt"

	first, err := Plan(
		[]Versioned{localA, localB},
		[]Versioned{remoteB, remoteC, remoteA},
	)
	if err != nil {
		t.Fatal(err)
	}

	second, err := Plan(
		[]Versioned{localB, localA},
		[]Versioned{remoteA, remoteB, remoteC},
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(first) != 2 || len(second) != 2 {
		t.Fatalf("expected two remote winners, got %d and %d", len(first), len(second))
	}

	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("plan changed with arrival order: %v versus %v", first, second)
		}
	}

	if first[0].Name != "a.txt" || first[1].Name != "c.txt" {
		t.Fatalf("unexpected sorted winners: %v", first)
	}
}

func TestPlanRejectsEquivocation(t *testing.T) {
	local := []Versioned{v(1, "node-a", "a")}
	remote := []Versioned{v(1, "node-a", "b")}

	if _, err := Plan(local, remote); !errors.Is(err, ErrEquivocation) {
		t.Fatalf("expected ErrEquivocation, got %v", err)
	}
}
