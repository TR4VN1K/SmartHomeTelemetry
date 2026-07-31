// Package main implements a small IoT Gateway & Exporter for a "Smart Home
// Metrics & Telemetry Processing" learning project.
//
// Pipeline:
//  1. Generate realistic sensor readings for several rooms/metrics.
//  2. Validate every reading using the Strategy pattern (TelemetryValidator).
//  3. Aggregate valid readings per room (MetricsAggregator).
//  4. Export the aggregated result as pretty-printed JSON (JSONExporter).
//
// Only the Go standard library is used (no third-party dependencies).
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"time"
)

// ---------------------------------------------------------------------------
// Domain models
// ---------------------------------------------------------------------------

// TelemetryReading represents a single measurement coming from a sensor.
type TelemetryReading struct {
	DeviceID   string  `json:"device_id"`
	Room       string  `json:"room"`
	MetricType string  `json:"metric_type"`
	Value      float64 `json:"value"`
	Timestamp  string  `json:"timestamp"` // RFC3339
}

// RoomSummary holds aggregated statistics for a single room.
type RoomSummary struct {
	Room          string  `json:"room"`
	AvgTemperature float64 `json:"avg_temperature"`
	AvgHumidity    float64 `json:"avg_humidity"`
	AvgCO2         float64 `json:"avg_co2"`
	TotalPowerKwh  float64 `json:"total_power_kwh"`
	ReadingCount   int     `json:"reading_count"`
}

// ---------------------------------------------------------------------------
// Validation layer (Strategy pattern)
// ---------------------------------------------------------------------------

// TelemetryValidator is the abstraction every concrete validator must
// satisfy. Using an interface here lets us plug in new validation rules
// (e.g. a future "OutlierValidator") without touching existing code —
// this is the Open/Closed Principle in practice.
type TelemetryValidator interface {
	Validate(reading TelemetryReading) error
}

// RangeValidator checks that a reading's value falls within a sane range
// for its declared metric type.
type RangeValidator struct {
	ranges map[string][2]float64 // metricType -> [min, max]
}

// NewRangeValidator builds a RangeValidator preloaded with realistic
// physical ranges for the metrics used in this project.
func NewRangeValidator() *RangeValidator {
	return &RangeValidator{
		ranges: map[string][2]float64{
			"temperature": {-10, 45},   // degrees Celsius
			"humidity":    {0, 100},    // percent
			"co2":         {300, 3000}, // ppm
			"power":       {0, 5000},   // watts
		},
	}
}

// Validate implements TelemetryValidator.
func (r *RangeValidator) Validate(reading TelemetryReading) error {
	bounds, known := r.ranges[reading.MetricType]
	if !known {
		return fmt.Errorf("unknown metric type %q", reading.MetricType)
	}
	if reading.Value < bounds[0] || reading.Value > bounds[1] {
		return fmt.Errorf("value %.2f for %q out of range [%.2f, %.2f]",
			reading.Value, reading.MetricType, bounds[0], bounds[1])
	}
	return nil
}

// TimestampValidator checks that the reading's timestamp is valid RFC3339.
type TimestampValidator struct{}

// Validate implements TelemetryValidator.
func (TimestampValidator) Validate(reading TelemetryReading) error {
	if _, err := time.Parse(time.RFC3339, reading.Timestamp); err != nil {
		return fmt.Errorf("invalid timestamp %q: %w", reading.Timestamp, err)
	}
	return nil
}

// runValidators applies every validator to a reading and returns the first
// error encountered, if any. Composing several small validators this way
// keeps each one focused on a single responsibility.
func runValidators(reading TelemetryReading, validators []TelemetryValidator) error {
	for _, v := range validators {
		if err := v.Validate(reading); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Aggregation layer
// ---------------------------------------------------------------------------

// MetricsAggregator turns a flat slice of readings into per-room summaries.
type MetricsAggregator interface {
	Aggregate(readings []TelemetryReading) map[string]RoomSummary
}

// DefaultAggregator is the concrete implementation used by the gateway.
type DefaultAggregator struct{}

// Aggregate implements MetricsAggregator. Temperature, humidity and CO2 are
// averaged per room, while power is summed (it represents consumption, not
// a level) and converted into an approximate kWh figure assuming each
// reading covers a 15-minute interval.
func (DefaultAggregator) Aggregate(readings []TelemetryReading) map[string]RoomSummary {
	const intervalHours = 0.25 // each power sample represents 15 minutes

	sums := map[string]map[string]float64{}   // room -> metric -> sum
	counts := map[string]map[string]int{}      // room -> metric -> count
	totalReadings := map[string]int{}          // room -> total valid readings

	ensure := func(room string) {
		if _, ok := sums[room]; !ok {
			sums[room] = map[string]float64{}
			counts[room] = map[string]int{}
		}
	}

	for _, r := range readings {
		ensure(r.Room)
		sums[r.Room][r.MetricType] += r.Value
		counts[r.Room][r.MetricType]++
		totalReadings[r.Room]++
	}

	result := make(map[string]RoomSummary)
	for room, metricSums := range sums {
		avg := func(metric string) float64 {
			if counts[room][metric] == 0 {
				return 0
			}
			return metricSums[metric] / float64(counts[room][metric])
		}
		result[room] = RoomSummary{
			Room:           room,
			AvgTemperature: round2(avg("temperature")),
			AvgHumidity:    round2(avg("humidity")),
			AvgCO2:         round2(avg("co2")),
			TotalPowerKwh:  round2(metricSums["power"] * intervalHours / 1000),
			ReadingCount:   totalReadings[room],
		}
	}
	return result
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}

// ---------------------------------------------------------------------------
// Export layer
// ---------------------------------------------------------------------------

// JSONExporter writes aggregated data somewhere. Abstracting this behind an
// interface makes it trivial to swap in, say, an HTTP or S3 exporter later.
type JSONExporter interface {
	Export(filepath string, data map[string]RoomSummary) error
}

// FileJSONExporter writes pretty-printed JSON to the local filesystem.
type FileJSONExporter struct{}

// Export implements JSONExporter.
func (FileJSONExporter) Export(filepath string, data map[string]RoomSummary) error {
	if len(data) == 0 {
		return errors.New("nothing to export: aggregation result is empty")
	}
	bytes, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal error: %w", err)
	}
	if err := os.WriteFile(filepath, bytes, 0o644); err != nil {
		return fmt.Errorf("write error: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Synthetic data generation
// ---------------------------------------------------------------------------

// generateReadings produces `count` semi-realistic telemetry readings,
// occasionally injecting an out-of-range value so the validation layer has
// something to reject (demonstrates the pipeline end-to-end).
func generateReadings(count int) []TelemetryReading {
	rooms := []string{"kitchen", "bedroom", "living_room"}
	metrics := []string{"temperature", "humidity", "co2", "power"}
	baseValues := map[string][2]float64{
		"temperature": {18, 26},
		"humidity":    {30, 60},
		"co2":         {400, 1200},
		"power":       {20, 1500},
	}

	readings := make([]TelemetryReading, 0, count)
	now := time.Now()

	for i := 0; i < count; i++ {
		room := rooms[rand.Intn(len(rooms))]
		metric := metrics[rand.Intn(len(metrics))]
		rng := baseValues[metric]
		value := rng[0] + rand.Float64()*(rng[1]-rng[0])

		// Roughly 5% of readings are deliberately corrupted to exercise
		// the validators.
		if rand.Intn(20) == 0 {
			value = rng[1] * 10
		}

		readings = append(readings, TelemetryReading{
			DeviceID:   fmt.Sprintf("dev-%s-%03d", metric, i),
			Room:       room,
			MetricType: metric,
			Value:      round2(value),
			Timestamp:  now.Add(-time.Duration(i) * 15 * time.Minute).Format(time.RFC3339),
		})
	}
	return readings
}

// ---------------------------------------------------------------------------
// Entry point
// ---------------------------------------------------------------------------

func main() {
	rand.Seed(time.Now().UnixNano())

	readings := generateReadings(80)

	validators := []TelemetryValidator{
		NewRangeValidator(),
		TimestampValidator{},
	}

	valid := make([]TelemetryReading, 0, len(readings))
	rejected := 0
	for _, r := range readings {
		if err := runValidators(r, validators); err != nil {
			rejected++
			continue
		}
		valid = append(valid, r)
	}

	var aggregator MetricsAggregator = DefaultAggregator{}
	summaries := aggregator.Aggregate(valid)

	var exporter JSONExporter = FileJSONExporter{}
	outputPath := "telemetry_report.json"
	if err := exporter.Export(outputPath, summaries); err != nil {
		fmt.Fprintf(os.Stderr, "export failed: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Generated:  %d readings\n", len(readings))
	fmt.Printf("Valid:      %d readings\n", len(valid))
	fmt.Printf("Rejected:   %d readings\n", rejected)
	fmt.Printf("Rooms:      %d summaries written to %s\n", len(summaries), outputPath)
}
