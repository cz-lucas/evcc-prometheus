//go:build e2e

package e2e

import (
	"strings"
	"testing"
	"time"
)

// Suite: malformed or unexpected data from EVCC must never crash or poison the exporter.
func TestNegativeSuite(t *testing.T) {
	// After the bad input a good message must still be processed.
	check := func(t *testing.T, bad ...string) {
		t.Helper()
		f, e := newConnectedExporter(t)
		f.Send(`{"homePower":1}`)
		e.waitMetric("evcc_home_power_watts 1")
		for _, m := range bad {
			f.Send(m)
		}
		f.Send(`{"homePower":2}`)
		e.waitMetric("evcc_home_power_watts 2")
		e.assertAlive()
		if c, _, _ := e.get("/ready"); c != 200 {
			t.Fatalf("ready = %d", c)
		}
	}

	invalid := map[string]string{
		"not json":                   `this is not json`,
		"empty message":              ``,
		"json array":                 `[1,2,3]`,
		"json scalar":                `42`,
		"json null":                  `null`,
		"truncated json":             `{"homePower":`,
		"wrong type homePower":       `{"homePower":"abc"}`,
		"wrong type tariff":          `{"tariffGrid":{"a":1}}`,
		"battery not object":         `{"battery":[1]}`,
		"battery bad soc":            `{"battery":{"devices":[{"name":"b","soc":"x"}]}}`,
		"battery devices not list":   `{"battery":{"devices":"x"}}`,
		"pv not list":                `{"pv":{"a":1}}`,
		"pv entity missing name":     `{"pv":[{"power":1}]}`,
		"pv entity empty name":       `{"pv":[{"name":"","power":1}]}`,
		"pv entity name wrong type":  `{"pv":[{"name":5,"power":1}]}`,
		"pv entity not object":       `{"pv":[1]}`,
		"pv bad power":               `{"pv":[{"name":"p","power":"high"}]}`,
		"consumer bad energy":        `{"consumers":[{"name":"c","energy":[]}]}`,
		"grid not object":            `{"grid":"x"}`,
		"grid bad currents":          `{"grid":{"currents":"x"}}`,
		"grid name wrong type":       `{"grid":{"name":1}}`,
		"loadpoint bad index":        `{"loadpoints.x.charging":true}`,
		"loadpoint negative index":   `{"loadpoints.-1.charging":true}`,
		"loadpoint too many parts":   `{"loadpoints.0.a.b":1}`,
		"loadpoint removal non-null": `{"loadpoints.0":{"x":1}}`,
		"loadpoint bad bool string":  `{"loadpoints.0.charging":"maybe"}`,
		"loadpoint bad bool type":    `{"loadpoints.0.charging":5}`,
		"loadpoint bad power":        `{"loadpoints.0.chargePower":"x"}`,
	}
	for name, msg := range invalid {
		t.Run(name, func(t *testing.T) { check(t, msg) })
	}

	t.Run("invalid message is applied atomically", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"homePower":1}`)
		e.waitMetric("evcc_home_power_watts 1")
		f.Send(`{"homePower":999,"tariffGrid":"bad"}`)
		f.Send(`{"tariffCo2":7}`)
		e.waitMetric("evcc_tariff_co2 7")
		if strings.Contains(e.metrics(), "evcc_home_power_watts 999") {
			t.Fatal("partially applied invalid message")
		}
		if strings.Contains(e.metrics(), "evcc_tariff_grid") {
			t.Fatal("invalid field exported")
		}
	})

	t.Run("failed list update keeps previous list", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"pv":[{"name":"p","power":10}]}`)
		e.waitMetric(`evcc_pv_power_watts{id="p",name=""} 10`)
		f.Send(`{"pv":[{"name":"p","power":"bad"}]}`)
		f.Send(`{"homePower":3}`)
		e.waitMetric("evcc_home_power_watts 3")
		e.waitMetric(`evcc_pv_power_watts{id="p",name=""} 10`)
	})

	t.Run("decode failures are logged", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`garbage`)
		eventually(t, 5*time.Second, "warn log", func() bool {
			return strings.Contains(e.out.String(), "Failed to decode message from EVCC")
		})
	})

	t.Run("binary frames are ignored", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.SendBinary([]byte(`{"homePower":77}`))
		f.Send(`{"homePower":1}`)
		e.waitMetric("evcc_home_power_watts 1")
		eventually(t, 5*time.Second, "log", func() bool {
			return strings.Contains(e.out.String(), "unknown type")
		})
		if strings.Contains(e.metrics(), "evcc_home_power_watts 77") {
			t.Fatal("binary payload was processed")
		}
	})

	t.Run("unknown fields are ignored", func(t *testing.T) {
		check(t, `{"foo":"bar","loadpoints.0.somethingNew":1,"loadpoints.0.mode":"pv"}`)
	})

	t.Run("flood of garbage", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		for i := 0; i < 500; i++ {
			f.Send(`{{{{`)
		}
		f.Send(`{"homePower":5}`)
		e.waitMetric("evcc_home_power_watts 5")
		e.assertAlive()
	})

	t.Run("very large message", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"homePower":1,"blob":"` + strings.Repeat("a", 5<<20) + `"}`)
		e.waitMetric("evcc_home_power_watts 1")
	})

	t.Run("numeric overflow", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"homePower":1e999}`)
		f.Send(`{"tariffCo2":0}`)
		e.waitMetric("evcc_tariff_co2 0")
		e.assertAlive()
	})

	t.Run("special characters in names are escaped", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"pv":[{"name":"p\"1\\","title":"Roof \"A\"\nline","power":1}]}`)
		e.waitMetric("evcc_pv_power_watts")
		if c, _, _ := e.get("/metrics"); c != 200 {
			t.Fatalf("metrics status %d", c)
		}
	})

	t.Run("unicode names", func(t *testing.T) {
		f, e := newConnectedExporter(t)
		f.Send(`{"pv":[{"name":"dach","title":"Süddach ☀","power":1}]}`)
		e.waitMetric(`name="Süddach ☀"`)
	})

	t.Run("http misuse", func(t *testing.T) {
		_, e := newConnectedExporter(t)
		for _, p := range []string{"/metrics?x=%zz", "/health/../x", "//"} {
			e.get(p)
		}
		e.assertAlive()
	})
}
