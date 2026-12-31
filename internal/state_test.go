package evccprometheus

import (
	"sync"
	"testing"
)

// TestStateStoreSnapshotDetachmentAndConcurrentAccess checks copy isolation and synchronized access.
func TestStateStoreSnapshotDetachmentAndConcurrentAccess(t *testing.T) {
	store := NewStateStore()
	store.Apply(StateUpdate{GridMeters: map[string]GridState{"main": {Currents: Field[[]float64]{Value: []float64{1, 2, 3}, Set: true}}}})
	snapshot := store.Snapshot()
	currents := snapshot.GridMeters["main"].Currents.Value
	currents[0] = 99
	if got := store.Snapshot().GridMeters["main"].Currents.Value[0]; got != 1 {
		t.Fatalf("stored current changed: %v", got)
	}
	var wait sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		wait.Add(1)
		go func(worker int) {
			defer wait.Done()
			for iteration := 0; iteration < 100; iteration++ {
				store.Apply(StateUpdate{ChargePoints: map[string]ChargePointState{"0": {Power: Field[float64]{Value: float64(worker*100 + iteration), Set: true}}}})
				_ = store.Snapshot()
			}
		}(worker)
	}
	wait.Wait()
}

func TestMergeChargePointHeatingClassificationControlsSOCCleanup(t *testing.T) {
	for _, test := range []struct {
		name        string
		current     ChargePointState
		update      ChargePointState
		wantCleared bool
	}{
		{"heating enabled in update", ChargePointState{}, ChargePointState{Heating: Field[bool]{Set: true, Value: true}, VehicleName: Field[string]{Set: true}, VehicleSOC: Field[float64]{Set: true, Value: 45}}, false},
		{"heating disabled in update", ChargePointState{Heating: Field[bool]{Set: true, Value: true}, VehicleSOC: Field[float64]{Set: true, Value: 45}}, ChargePointState{Heating: Field[bool]{Set: true}, Connected: Field[bool]{Set: true}}, true},
		{"heating cleared in update", ChargePointState{Heating: Field[bool]{Set: true, Value: true}, VehicleSOC: Field[float64]{Set: true, Value: 45}}, ChargePointState{Heating: Field[bool]{Set: true, Null: true}, Connected: Field[bool]{Set: true}}, true},
		{"ordinary loadpoint", ChargePointState{VehicleSOC: Field[float64]{Set: true, Value: 45}}, ChargePointState{VehicleName: Field[string]{Set: true, Null: true}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := mergeChargePoint(test.current, test.update).VehicleSOC
			if !got.Set || got.Null != test.wantCleared || (!test.wantCleared && got.Value != 45) {
				t.Errorf("vehicle SOC = %#v, want cleared = %t", got, test.wantCleared)
			}
		})
	}
}
