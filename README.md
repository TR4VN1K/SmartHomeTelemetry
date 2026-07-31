# Smart Home Metrics & Telemetry Processing

A demo pet project sitting at the intersection of Go and Python: it shows
how to build a simple but architecturally clean IoT telemetry pipeline
without a single third-party dependency.

The Go side emulates a smart-home gateway — it generates sensor readings,
runs them through a chain of validators (Strategy pattern), aggregates
them per room, and exports the result as JSON. The Python side reads that
JSON and, through a set of independent analytics modules (subclasses of an
abstract base class), calculates energy consumption, scores climate
comfort, and flags anomalies — printing everything as a readable console
report.

The project deliberately sticks to the standard library of both
languages — the focus is on architecture (interfaces, abstract classes,
separation of concerns), not external tooling.

## Repository structure

```
smart-home-telemetry/
├── go/
│   ├── go.mod
│   └── main.go        # IoT Gateway & Exporter
├── python/
│   └── analyzer.py     # Climate & Power Analyzer
└── README.md
```

## Part 1 — Go: IoT Gateway & Exporter (`go/main.go`)

* Models: `TelemetryReading`, `RoomSummary`.
* Validation (Strategy pattern): `TelemetryValidator` interface with
  `RangeValidator` and `TimestampValidator` implementations.
* Aggregation: `MetricsAggregator` interface + `DefaultAggregator`.
* Export: `JSONExporter` interface + `FileJSONExporter`.
* Generates 80 sensor readings across rooms (`kitchen`, `bedroom`,
  `living_room`) and metrics (`temperature`, `humidity`, `co2`, `power`);
  a portion of the values are deliberately corrupted to demonstrate the
  validators at work.
* The result is saved to `telemetry_report.json`.

### Run

```bash
cd go
go run main.go
```

After running, `telemetry_report.json` will appear in the `go/` directory.

## Part 2 — Python: Climate & Power Analyzer (`python/analyzer.py`)

* `RoomData` model built with `dataclasses`.
* Abstract base class `BaseAnalyticsModule` (`abc.ABC`) with a
  `process(rooms_data) -> dict` method.
* Analytics modules:
  * `EnergyConsumptionModule` — finds the highest-consuming room, total
    consumption, and an estimated cost.
  * `ClimateComfortModule` — scores comfort in living areas
    (temperature/humidity/CO2).
  * `AnomalyDetectorModule` — flags critical metric deviations.
* `TelemetryReportGenerator` — loads the JSON, runs every module, and
  prints a formatted report with tables and ASCII progress bars
  (`[████████░░] 80%`), with I/O and parsing error handling.

### Run

```bash
cd python
python3 analyzer.py ../go/telemetry_report.json
```

If no path is given, it defaults to `telemetry_report.json` in the
current directory.

## Full pipeline

```bash
cd go && go run main.go && cd ../python && python3 analyzer.py ../go/telemetry_report.json
```
