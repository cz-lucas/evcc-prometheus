package evccprometheus

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

// TestMetricsCollectorExportsRoundedMetricsAndRemovesReplacedEntities checks rounded samples, labels, and list reconciliation.
func TestMetricsCollectorExportsRoundedMetricsAndRemovesReplacedEntities(t *testing.T) {
	store := NewStateStore()
	store.Apply(StateUpdate{
		HomePower:  Field[float64]{Value: 1842.4, Set: true},
		TariffGrid: Field[float64]{Value: 0.324564, Set: true}, TariffFeedIn: Field[float64]{Value: 0.08216, Set: true}, TariffCo2: Field[float64]{Value: 252.46, Set: true},
		Batteries: map[string]BatteryState{"home": {SOC: Field[float64]{Value: 72.56, Set: true}, Power: Field[float64]{Value: -650.4, Set: true}, Energy: Field[float64]{Value: 8.765, Set: true}}}, ReplaceBattery: true,
		PVSystems: map[string]PVState{
			"roof": {Power: Field[float64]{Value: 1250.6, Set: true}, Energy: Field[float64]{Value: 2.345, Set: true}},
			"shed": {Power: Field[float64]{Value: 350, Set: true}},
		}, ReplacePV: true,
		Consumers:  map[string]ConsumerState{"water": {Power: Field[float64]{Value: 400.6, Set: true}, Energy: Field[float64]{Value: 1.236, Set: true}}},
		GridMeters: map[string]GridState{"main": {Power: Field[float64]{Value: -120.6, Set: true}, Energy: Field[float64]{Value: 4.567, Set: true}, Currents: Field[[]float64]{Value: []float64{4.1236, 5.1236, 6.1236}, Set: true}}}, ReplaceGrid: true,
		ChargePoints: map[string]ChargePointState{"0": {
			Name: Field[string]{Value: "garage-wallbox", Set: true}, Charging: Field[bool]{Value: true, Set: true},
			Power: Field[float64]{Value: 7000.6, Set: true}, ChargedEnergy: Field[float64]{Value: 3.456, Set: true},
			VehicleSOC: Field[float64]{Value: 61.26, Set: true}, VehicleRange: Field[float64]{Value: 212.7, Set: true},
			VehicleOdometer: Field[float64]{Value: 12345.7, Set: true},
		}},
	})
	registry := prometheus.NewRegistry()
	registry.MustRegister(NewMetricsCollector(store, "ws://localhost/ws"))
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("Gather(): %v", err)
	}
	values := map[string]map[string]float64{}
	for _, family := range families {
		values[family.GetName()] = map[string]float64{}
		for _, metric := range family.GetMetric() {
			labels := map[string]string{}
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}
			key := labels["id"] + labels["phase"]
			values[family.GetName()][key] = metric.GetGauge().GetValue()
		}
	}
	for metric, test := range map[string]struct {
		key  string
		want float64
	}{
		"evcc_home_power_watts": {"", 1842},
		"evcc_tariff_grid":      {"", 0.32456}, "evcc_tariff_feed_in": {"", 0.08216}, "evcc_tariff_co2": {"", 252.5},
		"evcc_battery_soc": {"home", 72.6}, "evcc_pv_power_watts": {"roof", 1251},
		"evcc_battery_power_watts": {"home", -650}, "evcc_battery_energy_kwh": {"home", 8.77},
		"evcc_pv_power_watts_shed": {"shed", 350}, "evcc_pv_energy_kwh": {"roof", 2.35},
		"evcc_consumer_power_watts": {"water", 401}, "evcc_consumer_energy_kwh": {"water", 1.24},
		"evcc_grid_power_watts": {"main", -121}, "evcc_grid_energy_kwh": {"main", 4.57},
		"evcc_grid_current_amperes": {"main2", 5.124},
		"evcc_chargepoint_charging": {"garage-wallbox", 1}, "evcc_chargepoint_power_watts": {"garage-wallbox", 7001},
		"evcc_chargepoint_charged_energy_kwh": {"garage-wallbox", 3.46}, "evcc_vehicle_soc_percent": {"garage-wallbox", 61.3},
		"evcc_vehicle_range_kilometers": {"garage-wallbox", 213}, "evcc_vehicle_odometer_kilometers": {"garage-wallbox", 12346},
	} {
		name := metric
		if name == "evcc_pv_power_watts_shed" {
			name = "evcc_pv_power_watts"
		}
		if got := values[name][test.key]; got != test.want {
			t.Errorf("%s[%s] = %v, want %v", name, test.key, got, test.want)
		}
	}
	store.Apply(StateUpdate{PVSystems: map[string]PVState{}, ReplacePV: true})
	families, err = registry.Gather()
	if err != nil {
		t.Fatalf("Gather() after removal: %v", err)
	}
	for _, family := range families {
		if family.GetName() == "evcc_pv_power_watts" {
			t.Fatalf("removed PV still exported: %v", family)
		}
	}
}

func TestMetricsCollectorExportsEVCCReadiness(t *testing.T) {
	previousReady := appReady.Load()
	t.Cleanup(func() { appReady.Store(previousReady) })

	store := NewStateStore()
	registry := prometheus.NewRegistry()
	registry.MustRegister(NewMetricsCollector(store, "ws://localhost/ws"))

	for _, test := range []struct {
		ready bool
		want  float64
	}{{ready: false, want: 0}, {ready: true, want: 1}} {
		appReady.Store(test.ready)
		families, err := registry.Gather()
		if err != nil {
			t.Fatalf("Gather(): %v", err)
		}
		for _, family := range families {
			if family.GetName() == "evcc_connected" {
				if got := family.GetMetric()[0].GetGauge().GetValue(); got != test.want {
					t.Errorf("evcc_connected = %v, want %v", got, test.want)
				}
				goto found
			}
		}
		t.Fatal("evcc_connected metric not found")
	found:
	}
}

func TestCollectorExportsHeatingLoadpointsAsHeatpumps(t *testing.T) {
	store := NewStateStore()
	decoded, err := NewDecoder().Decode(`{"loadpoints.1.name":"hp","loadpoints.1.chargerFeatureHeating":true,"loadpoints.1.charging":true,"loadpoints.1.chargePower":1500.4,"loadpoints.1.chargedEnergy":2.345,"loadpoints.1.vehicleSoc":45.26}`)
	if err != nil {
		t.Fatal(err)
	}
	store.Apply(decoded)
	registry := prometheus.NewRegistry()
	registry.MustRegister(NewMetricsCollector(store, "ws://localhost/ws"))
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]float64{}
	for _, family := range families {
		got[family.GetName()] = family.GetMetric()[0].GetGauge().GetValue()
	}
	for name, want := range map[string]float64{
		"evcc_heatpump_active": 1, "evcc_heatpump_power_watts": 1500, "evcc_heatpump_energy_kwh": 2.35, "evcc_heatpump_temperature_celsius": 45.3,
	} {
		if got[name] != want {
			t.Errorf("%s = %v, want %v", name, got[name], want)
		}
	}
	if _, ok := got["evcc_chargepoint_power_watts"]; ok {
		t.Error("heating loadpoint exported as chargepoint")
	}
}

func TestHeatpumpTemperatureSurvivesVehicleCleanup(t *testing.T) {
	decoder, store := NewDecoder(), NewStateStore()
	registry := prometheus.NewRegistry()
	registry.MustRegister(NewMetricsCollector(store, "ws://localhost/ws"))

	for _, test := range []struct {
		message string
		want    float64
		present bool
	}{
		{`{"loadpoints.1.name":"hp","loadpoints.1.chargerFeatureHeating":true,"loadpoints.1.vehicleName":"","loadpoints.1.vehicleSoc":45.26}`, 45.3, true},
		{`{"loadpoints.1.vehicleName":null}`, 45.3, true},
		{`{"loadpoints.1.connected":false}`, 45.3, true},
		{`{"loadpoints.1.vehicleName":"first"}`, 45.3, true},
		{`{"loadpoints.1.vehicleName":"second"}`, 45.3, true},
		{`{"loadpoints.1.connected":false,"loadpoints.1.vehicleSoc":46.14}`, 46.1, true},
		{`{"loadpoints.1.vehicleSoc":null}`, 0, false},
	} {
		update, err := decoder.Decode(test.message)
		if err != nil {
			t.Fatalf("Decode(%s): %v", test.message, err)
		}
		store.Apply(update)
		families, err := registry.Gather()
		if err != nil {
			t.Fatalf("Gather(): %v", err)
		}
		found := false
		for _, family := range families {
			if family.GetName() == "evcc_heatpump_temperature_celsius" {
				found = true
				if got := family.GetMetric()[0].GetGauge().GetValue(); got != test.want {
					t.Errorf("after %s: temperature = %v, want %v", test.message, got, test.want)
				}
			}
		}
		if found != test.present {
			t.Errorf("after %s: temperature present = %t, want %t", test.message, found, test.present)
		}
	}
}

func TestCollectorWorksWithoutOptionalDevices(t *testing.T) {
	for name, message := range map[string]string{
		"empty state":            ``,
		"empty object":           `{}`,
		"no devices":             `{"homePower":500,"battery":null,"pv":null,"consumers":null,"grid":null,"loadpoints.0":null}`,
		"empty lists":            `{"battery":{"devices":[]},"pv":[],"consumers":[],"grid":null}`,
		"bare loadpoint":         `{"loadpoints.0.name":"lp"}`,
		"bare heating loadpoint": `{"loadpoints.0.chargerFeatureHeating":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			store := NewStateStore()
			if message != "" {
				update, err := NewDecoder().Decode(message)
				if err != nil {
					t.Fatalf("Decode(): %v", err)
				}
				store.Apply(update)
			}
			registry := prometheus.NewRegistry()
			registry.MustRegister(NewMetricsCollector(store, "ws://localhost/ws"))
			families, err := registry.Gather()
			if err != nil {
				t.Fatalf("Gather(): %v", err)
			}
			for _, family := range families {
				switch family.GetName() {
				case "evcc_connected", "evcc_home_power_watts":
				default:
					t.Errorf("unexpected metric %s without devices", family.GetName())
				}
			}
		})
	}
}
