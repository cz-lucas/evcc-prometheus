//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// Suite: every exported metric family, fed by realistic EVCC messages.
func TestMetricsSuite(t *testing.T) {
	t.Run("site level values", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"homePower":1234.4,"tariffGrid":0.123456,"tariffFeedIn":0.08,"tariffCo2":311.26}`)
		e.waitSample("evcc_home_power_watts 1234")
		e.waitSample("evcc_tariff_grid 0.12346")
		e.waitSample("evcc_tariff_feed_in 0.08")
		e.waitSample("evcc_tariff_co2 311.3")
	})

	t.Run("partial updates keep previous values", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"homePower":100,"tariffGrid":0.3}`)
		e.waitSample("evcc_home_power_watts 100")
		f.Send(`{"homePower":200}`)
		e.waitSample("evcc_home_power_watts 200")
		e.waitSample("evcc_tariff_grid 0.3")
	})

	t.Run("null removes a series", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"homePower":100}`)
		e.waitSample("evcc_home_power_watts 100")
		f.Send(`{"homePower":null}`)
		e.waitNoMetric("evcc_home_power_watts")
	})

	t.Run("battery", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"battery":{"devices":[{"name":"b1","title":"Home Battery","soc":55.5,"power":-300,"energy":10.123}]}}`)
		e.waitSample(`evcc_battery_soc{id="b1",name="Home Battery"} 55.5`)
		e.waitSample(`evcc_battery_power_watts{id="b1",name="Home Battery"} -300`)
		e.waitSample(`evcc_battery_energy_kwh{id="b1",name="Home Battery"} 10.12`)
		f.Send(`{"battery":null}`)
		e.waitNoMetric("evcc_battery_soc")
	})

	t.Run("battery list replacement drops removed devices", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"battery":{"devices":[{"name":"b1","soc":1},{"name":"b2","soc":2}]}}`)
		e.waitMetric(`id="b2"`)
		f.Send(`{"battery":{"devices":[{"name":"b1","soc":3}]}}`)
		e.waitNoMetric(`id="b2"`)
		e.waitSample(`evcc_battery_soc{id="b1",name=""} 3`)
	})

	t.Run("pv", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"pv":[{"name":"pv1","title":"Roof","power":4000.4,"energy":1.239},{"name":"pv2","title":"Garage","power":50,"energy":2}]}`)
		e.waitSample(`evcc_pv_power_watts{id="pv1",name="Roof"} 4000`)
		e.waitSample(`evcc_pv_energy_kwh{id="pv1",name="Roof"} 1.24`)
		e.waitSample(`evcc_pv_power_watts{id="pv2",name="Garage"} 50`)
		f.Send(`{"pv":[{"name":"pv1","title":"Roof","power":1}]}`)
		e.waitNoMetric(`id="pv2"`)
	})

	t.Run("consumers", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"consumers":[{"name":"c1","title":"Sauna","power":2000,"energy":3.5}]}`)
		e.waitSample(`evcc_consumer_power_watts{id="c1",name="Sauna"} 2000`)
		e.waitSample(`evcc_consumer_energy_kwh{id="c1",name="Sauna"} 3.5`)
	})

	t.Run("grid with phase currents", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"grid":{"name":"g1","title":"Grid","power":-500,"energy":99.999,"currents":[1.2345,2,3]}}`)
		e.waitSample(`evcc_grid_power_watts{id="g1",name="Grid"} -500`)
		e.waitSample(`evcc_grid_energy_kwh{id="g1",name="Grid"} 100`)
		e.waitSample(`evcc_grid_current_amperes{id="g1",name="Grid",phase="1"} 1.235`)
		e.waitMetric(`phase="3"`)
		f.Send(`{"grid":null}`)
		e.waitNoMetric("evcc_grid_power_watts")
	})

	t.Run("grid without name uses default id", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"grid":{"power":10}}`)
		e.waitSample(`evcc_grid_power_watts{id="grid",name=""} 10`)
	})

	t.Run("charge point with vehicle", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"loadpoints.0.name":"Garage","loadpoints.0.charging":true,"loadpoints.0.connected":"true",` +
			`"loadpoints.0.chargePower":11000.2,"loadpoints.0.chargedEnergy":5.678,"loadpoints.0.vehicleName":"car",` +
			`"loadpoints.0.vehicleSoc":80.04,"loadpoints.0.vehicleRange":250.4,"loadpoints.0.vehicleOdometer":12345.6}`)
		e.waitSample(`evcc_chargepoint_charging{id="Garage",name="Garage"} 1`)
		e.waitSample(`evcc_chargepoint_connected{id="Garage",name="Garage"} 1`)
		e.waitSample(`evcc_chargepoint_power_watts{id="Garage",name="Garage"} 11000`)
		e.waitSample(`evcc_chargepoint_charged_energy_kwh{id="Garage",name="Garage"} 5.68`)
		e.waitSample(`evcc_vehicle_soc_percent{id="Garage",name="Garage"} 80`)
		e.waitSample(`evcc_vehicle_range_kilometers{id="Garage",name="Garage"} 250`)
		e.waitSample(`evcc_vehicle_odometer_kilometers{id="Garage",name="Garage"} 12346`)
	})

	t.Run("charge point without name uses index", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"loadpoints.3.charging":false}`)
		e.waitSample(`evcc_chargepoint_charging{id="3",name=""} 0`)
	})

	t.Run("vehicle disconnect clears vehicle telemetry", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"loadpoints.0.name":"lp","loadpoints.0.connected":true,"loadpoints.0.vehicleSoc":50,"loadpoints.0.vehicleRange":100}`)
		e.waitMetric("evcc_vehicle_soc_percent")
		f.Send(`{"loadpoints.0.connected":false}`)
		e.waitNoMetric("evcc_vehicle_soc_percent")
		e.waitNoMetric("evcc_vehicle_range_kilometers")
		e.waitMetric("evcc_chargepoint_connected")
	})

	t.Run("vehicle change resets stale telemetry", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"loadpoints.0.name":"lp","loadpoints.0.vehicleName":"a","loadpoints.0.vehicleSoc":50,"loadpoints.0.vehicleRange":100}`)
		e.waitMetric("evcc_vehicle_range_kilometers")
		f.Send(`{"loadpoints.0.vehicleName":"b"}`)
		e.waitNoMetric("evcc_vehicle_range_kilometers")
	})

	t.Run("loadpoint removal", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"loadpoints.0.name":"lp","loadpoints.0.charging":true}`)
		e.waitMetric("evcc_chargepoint_charging")
		f.Send(`{"loadpoints.0":null}`)
		e.waitNoMetric("evcc_chargepoint_charging")
	})

	t.Run("multiple loadpoints", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"loadpoints.0.name":"A","loadpoints.0.chargePower":1,"loadpoints.1.name":"B","loadpoints.1.chargePower":2}`)
		e.waitSample(`evcc_chargepoint_power_watts{id="A",name="A"} 1`)
		e.waitSample(`evcc_chargepoint_power_watts{id="B",name="B"} 2`)
	})

	t.Run("heatpump", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"loadpoints.0.name":"HP","loadpoints.0.chargerFeatureHeating":true,"loadpoints.0.charging":true,` +
			`"loadpoints.0.chargePower":1500,"loadpoints.0.chargedEnergy":7.891,"loadpoints.0.vehicleSoc":45.55}`)
		e.waitSample(`evcc_heatpump_active{id="HP",name="HP"} 1`)
		e.waitSample(`evcc_heatpump_power_watts{id="HP",name="HP"} 1500`)
		e.waitSample(`evcc_heatpump_energy_kwh{id="HP",name="HP"} 7.89`)
		e.waitSample(`evcc_heatpump_temperature_celsius{id="HP",name="HP"} 45.6`)
		body := e.metrics()
		for _, absent := range []string{"evcc_chargepoint_", "evcc_vehicle_"} {
			if strings.Contains(body, absent) {
				t.Fatalf("heatpump must not export %s", absent)
			}
		}
	})

	t.Run("string encoded heating flag", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"loadpoints.0.name":"HP","loadpoints.0.chargerFeatureHeating":"true","loadpoints.0.charging":"false"}`)
		e.waitSample(`evcc_heatpump_active{id="HP",name="HP"} 0`)
	})

	t.Run("full site snapshot", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"homePower":1,"pv":[{"name":"p","power":2}],"battery":{"devices":[{"name":"b","soc":3}]},` +
			`"consumers":[{"name":"c","power":4}],"grid":{"power":5},"loadpoints.0.chargePower":6,"unknown":{"x":1}}`)
		e.waitSample("evcc_home_power_watts 1")
		for _, m := range []string{"evcc_pv_power_watts", "evcc_battery_soc", "evcc_consumer_power_watts", "evcc_grid_power_watts", "evcc_chargepoint_power_watts"} {
			e.waitMetric(m)
		}
	})
}
