package evccprometheus

import (
	"strconv"

	"github.com/prometheus/client_golang/prometheus"
)

type MetricsCollector struct {
	state       StateReader
	evccURL     string
	descriptors metricDescriptors
}
type metricDescriptors struct {
	homePower, tariffGrid, tariffFeedIn, tariffCo2, batterySOC, batteryPower, batteryEnergy, pvPower, pvEnergy, consumerPower, consumerEnergy *prometheus.Desc
	gridPower, gridEnergy, gridCurrent                                                                   *prometheus.Desc
	chargePointCharging, chargePointConnected, chargePointPower, chargePointEnergy                       *prometheus.Desc
	vehicleSOC, vehicleRange, vehicleOdometer                                                            *prometheus.Desc
	heatpumpActive, heatpumpPower, heatpumpEnergy, heatpumpTemperature *prometheus.Desc
	evccConnected                                                                                        *prometheus.Desc
}

// NewMetricsCollector creates descriptors and binds collection to a state reader and source ID.
func NewMetricsCollector(state StateReader, evccURL string) *MetricsCollector {
	entity := func(name, help, label1, label2 string, labels ...string) *prometheus.Desc {
		allLabels := []string{label1, label2}
		allLabels = append(allLabels, labels...)
		return prometheus.NewDesc(name, help, allLabels, nil)
	}
	return &MetricsCollector{state: state, evccURL: evccURL, descriptors: metricDescriptors{
		homePower:            prometheus.NewDesc("evcc_home_power_watts", "House power consumption in watts.", nil, nil),
		tariffGrid:           prometheus.NewDesc("evcc_tariff_grid", "Current grid electricity price per kilowatt-hour in the configured currency.", nil, nil),
		tariffFeedIn:         prometheus.NewDesc("evcc_tariff_feed_in", "Current feed-in electricity price per kilowatt-hour in the configured currency.", nil, nil),
		tariffCo2:            prometheus.NewDesc("evcc_tariff_co2", "Current grid CO2 intensity in grams per kilowatt-hour.", nil, nil),
		batterySOC:           entity("evcc_battery_soc", "Battery state of charge in percent.", "id", "name"),
		batteryPower:         entity("evcc_battery_power_watts", "Battery power in watts.", "id", "name"),
		batteryEnergy:        entity("evcc_battery_energy_kwh", "Battery energy in kilowatt-hours.", "id", "name"),
		pvPower:              entity("evcc_pv_power_watts", "PV system power in watts.", "id", "name"),
		pvEnergy:             entity("evcc_pv_energy_kwh", "PV system energy in kilowatt-hours.", "id", "name"),
		consumerPower:        entity("evcc_consumer_power_watts", "Consumer power in watts.", "id", "name"),
		consumerEnergy:       entity("evcc_consumer_energy_kwh", "Consumer energy in kilowatt-hours.", "id", "name"),
		gridPower:            entity("evcc_grid_power_watts", "Grid meter power in watts.", "id", "name"),
		gridEnergy:           entity("evcc_grid_energy_kwh", "Grid meter energy in kilowatt-hours.", "id", "name"),
		gridCurrent:          entity("evcc_grid_current_amperes", "Grid current in amperes.", "id", "phase", "name"),
		chargePointCharging:  entity("evcc_chargepoint_charging", "Whether a charge point is charging, as 0 or 1.", "id", "name"),
		chargePointConnected: entity("evcc_chargepoint_connected", "Whether a vehicle is connected to a charge point, as 0 or 1.", "id", "name"),
		chargePointPower:     entity("evcc_chargepoint_power_watts", "Charge point power in watts.", "id", "name"),
		chargePointEnergy:    entity("evcc_chargepoint_charged_energy_kwh", "Energy charged by a charge point in kilowatt-hours.", "id", "name"),
		vehicleSOC:           entity("evcc_vehicle_soc_percent", "Vehicle state of charge in percent, associated with a loadpoint.", "id", "name"),
		vehicleRange:         entity("evcc_vehicle_range_kilometers", "Vehicle range in kilometers, associated with a loadpoint.", "id", "name"),
		vehicleOdometer:      entity("evcc_vehicle_odometer_kilometers", "Vehicle odometer in kilometers, associated with a loadpoint.", "id", "name"),
		heatpumpActive:       entity("evcc_heatpump_active", "Whether a heatpump is heating, as 0 or 1.", "id", "name"),
		heatpumpPower:        entity("evcc_heatpump_power_watts", "Heatpump power in watts.", "id", "name"),
		heatpumpEnergy:       entity("evcc_heatpump_energy_kwh", "Energy consumed by a heatpump in kilowatt-hours.", "id", "name"),
		heatpumpTemperature:  entity("evcc_heatpump_temperature_celsius", "Heatpump temperature in degrees Celsius.", "id", "name"),
		evccConnected:        prometheus.NewDesc("evcc_connected", "Whether the EVCC is connected, as 0 or 1.", []string{"url"}, nil),
	}}
}

// Describe sends every metric descriptor so Prometheus can validate collector registration.
func (c *MetricsCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range c.descriptorList() {
		ch <- desc
	}
}

// Collect emits samples for fields present in one detached state snapshot.
func (c *MetricsCollector) Collect(ch chan<- prometheus.Metric) {
	// Each scrape uses one consistent snapshot; absent and removed values emit no series.
	snapshot := c.state.Snapshot()
	collectBool(ch, c.descriptors.evccConnected, Field[bool]{Value: appReady.Load(), Set: true}, c.evccURL)
	collectFloat(ch, c.descriptors.homePower, snapshot.HomePower, 0)
	collectFloat(ch, c.descriptors.tariffGrid, snapshot.TariffGrid, 5)
	collectFloat(ch, c.descriptors.tariffFeedIn, snapshot.TariffFeedIn, 5)
	collectFloat(ch, c.descriptors.tariffCo2, snapshot.TariffCo2, 1)

	for id, value := range snapshot.Batteries {
		collectFloat(ch, c.descriptors.batterySOC, value.SOC, 1, id, fieldString(value.Name))
		collectFloat(ch, c.descriptors.batteryPower, value.Power, 0, id, fieldString(value.Name))
		collectFloat(ch, c.descriptors.batteryEnergy, value.Energy, 2, id, fieldString(value.Name))
	}
	for id, value := range snapshot.PVSystems {
		collectFloat(ch, c.descriptors.pvPower, value.Power, 0, id, fieldString(value.Name))
		collectFloat(ch, c.descriptors.pvEnergy, value.Energy, 2, id, fieldString(value.Name))
	}
	for id, value := range snapshot.Consumers {
		collectFloat(ch, c.descriptors.consumerPower, value.Power, 0, id, fieldString(value.Name))
		collectFloat(ch, c.descriptors.consumerEnergy, value.Energy, 2, id, fieldString(value.Name))
	}
	for id, value := range snapshot.GridMeters {
		collectFloat(ch, c.descriptors.gridPower, value.Power, 0, id, fieldString(value.Name))
		collectFloat(ch, c.descriptors.gridEnergy, value.Energy, 2, id, fieldString(value.Name))
		if value.Currents.Set && !value.Currents.Null {
			for phase, current := range value.Currents.Value {
				ch <- prometheus.MustNewConstMetric(c.descriptors.gridCurrent, prometheus.GaugeValue, roundFloat(current, 3), id, strconv.Itoa(phase+1), fieldString(value.Name))
			}
		}
	}
	for id, point := range snapshot.ChargePoints {
		entityID := id
		if point.Name.Set && !point.Name.Null && point.Name.Value != "" {
			entityID = point.Name.Value
		}
		name := fieldString(point.Name)
		// EVCC models heatpumps as heating loadpoints; they report temperature in the vehicle SoC field.
		if point.Heating.Set && !point.Heating.Null && point.Heating.Value {
			collectBool(ch, c.descriptors.heatpumpActive, point.Charging, entityID, name)
			collectFloat(ch, c.descriptors.heatpumpPower, point.Power, 0, entityID, name)
			collectFloat(ch, c.descriptors.heatpumpEnergy, point.ChargedEnergy, 2, entityID, name)
			collectFloat(ch, c.descriptors.heatpumpTemperature, point.VehicleSOC, 1, entityID, name)
			continue
		}
		collectBool(ch, c.descriptors.chargePointCharging, point.Charging, entityID, name)
		collectBool(ch, c.descriptors.chargePointConnected, point.Connected, entityID, name)
		collectFloat(ch, c.descriptors.chargePointPower, point.Power, 0, entityID, name)
		collectFloat(ch, c.descriptors.chargePointEnergy, point.ChargedEnergy, 2, entityID, name)
		collectFloat(ch, c.descriptors.vehicleSOC, point.VehicleSOC, 1, entityID, name)
		collectFloat(ch, c.descriptors.vehicleRange, point.VehicleRange, 0, entityID, name)
		collectFloat(ch, c.descriptors.vehicleOdometer, point.VehicleOdometer, 0, entityID, name)
	}
}

// descriptorList returns all descriptors owned by this collector.
func (c *MetricsCollector) descriptorList() []*prometheus.Desc {
	d := c.descriptors
	return []*prometheus.Desc{d.homePower, d.tariffGrid, d.tariffFeedIn, d.tariffCo2, d.batterySOC, d.batteryPower, d.batteryEnergy, d.pvPower, d.pvEnergy, d.consumerPower, d.consumerEnergy, d.gridPower, d.gridEnergy, d.gridCurrent, d.chargePointCharging, d.chargePointConnected, d.chargePointPower, d.chargePointEnergy, d.vehicleSOC, d.vehicleRange, d.vehicleOdometer, d.heatpumpActive, d.heatpumpPower, d.heatpumpEnergy, d.heatpumpTemperature, d.evccConnected}
}

// collectFloat emits a gauge when its field is present and non-null.
func collectFloat(ch chan<- prometheus.Metric, desc *prometheus.Desc, value Field[float64], precision uint, labels ...string) {
	if value.Set && !value.Null {
		ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, roundFloat(value.Value, precision), labels...)
	}
}

// collectBool converts a present boolean field to a 0-or-1 gauge.
func collectBool(ch chan<- prometheus.Metric, desc *prometheus.Desc, value Field[bool], labels ...string) {
	if !value.Set || value.Null {
		return
	}
	number := 0.0
	if value.Value {
		number = 1
	}
	ch <- prometheus.MustNewConstMetric(desc, prometheus.GaugeValue, number, labels...)
}

func fieldString(value Field[string]) string {
	if value.Set && !value.Null {
		return value.Value
	}
	return ""
}
