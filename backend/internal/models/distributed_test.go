package models

import (
	"reflect"
	"testing"
)

func TestAllocateVirtualUsersUneven(t *testing.T) {
	got, err := AllocateVirtualUsers(1000, 3)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{334, 333, 333}; !reflect.DeepEqual(got, want) {
		t.Fatalf("allocation = %v, want %v", got, want)
	}
	sum := 0
	for _, allocation := range got {
		sum += allocation
	}
	if sum != 1000 {
		t.Fatalf("allocations sum to %d, want 1000", sum)
	}
}

func TestAllocateVirtualUsersRejectsUnsafeCounts(t *testing.T) {
	for _, input := range [][2]int{{0, 2}, {100, 1}, {1, 2}, {100, MaxDistributedWorkers + 1}} {
		if _, err := AllocateVirtualUsers(input[0], input[1]); err == nil {
			t.Errorf("AllocateVirtualUsers(%d, %d) accepted", input[0], input[1])
		}
	}
}
