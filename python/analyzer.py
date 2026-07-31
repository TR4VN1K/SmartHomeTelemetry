"""Climate & Power Analyzer.

Reads the JSON report produced by the Go IoT Gateway (main.go), runs a set
of pluggable analytics modules over it, and prints a formatted console
report. Uses only the Python standard library.

Run:
    python3 analyzer.py [path/to/telemetry_report.json]
"""

from __future__ import annotations

import json
import sys
from abc import ABC, abstractmethod
from dataclasses import dataclass, field


# ---------------------------------------------------------------------------
# Domain model
# ---------------------------------------------------------------------------

@dataclass
class RoomData:
    """Typed view of one room's aggregated telemetry (mirrors RoomSummary
    from the Go side)."""

    room: str
    avg_temperature: float
    avg_humidity: float
    avg_co2: float
    total_power_kwh: float
    reading_count: int


# Rooms considered "living spaces" for comfort scoring.
LIVING_ROOMS = {"bedroom", "living_room"}

# Approximate electricity price used for the cost estimate.
PRICE_PER_KWH = 0.15  # USD


# ---------------------------------------------------------------------------
# Analytics module abstraction (Template Method / Strategy hybrid)
# ---------------------------------------------------------------------------

class BaseAnalyticsModule(ABC):
    """Abstract base class every analytics module must extend.

    Each module receives the same `rooms_data` dictionary and returns its
    own result dictionary; the report generator simply collects and
    displays them, so new modules can be added without changing existing
    code (Open/Closed Principle).
    """

    #: Human readable name shown in the console report.
    name: str = "Base Module"

    @abstractmethod
    def process(self, rooms_data: dict[str, RoomData]) -> dict:
        """Analyze rooms_data and return a result dictionary."""
        raise NotImplementedError


class EnergyConsumptionModule(BaseAnalyticsModule):
    """Finds the highest-consuming room and estimates total cost."""

    name = "Energy Consumption"

    def process(self, rooms_data: dict[str, RoomData]) -> dict:
        if not rooms_data:
            return {"top_room": None, "total_kwh": 0.0, "estimated_cost": 0.0}

        top_room = max(rooms_data.values(), key=lambda r: r.total_power_kwh)
        total_kwh = sum(r.total_power_kwh for r in rooms_data.values())

        return {
            "top_room": top_room.room,
            "top_room_kwh": round(top_room.total_power_kwh, 2),
            "total_kwh": round(total_kwh, 2),
            "estimated_cost": round(total_kwh * PRICE_PER_KWH, 2),
        }


class ClimateComfortModule(BaseAnalyticsModule):
    """Scores comfort in living areas based on temperature/humidity/CO2."""

    name = "Climate Comfort"

    # Comfortable bands.
    TEMP_RANGE = (20.0, 24.0)
    HUMIDITY_RANGE = (30.0, 60.0)
    CO2_MAX = 1000.0

    def process(self, rooms_data: dict[str, RoomData]) -> dict:
        verdicts = {}
        for room, data in rooms_data.items():
            if room not in LIVING_ROOMS:
                continue

            score = 0
            checks = 3
            if self.TEMP_RANGE[0] <= data.avg_temperature <= self.TEMP_RANGE[1]:
                score += 1
            if self.HUMIDITY_RANGE[0] <= data.avg_humidity <= self.HUMIDITY_RANGE[1]:
                score += 1
            if data.avg_co2 <= self.CO2_MAX:
                score += 1

            ratio = score / checks
            verdict = "Comfortable" if ratio >= 0.66 else "Needs attention"
            verdicts[room] = {
                "score_ratio": round(ratio, 2),
                "verdict": verdict,
            }
        return verdicts


class AnomalyDetectorModule(BaseAnalyticsModule):
    """Flags critical metric deviations as warnings."""

    name = "Anomaly Detector"

    TEMP_CRITICAL = (10.0, 30.0)
    HUMIDITY_CRITICAL_MAX = 80.0
    CO2_CRITICAL_MAX = 1500.0

    def process(self, rooms_data: dict[str, RoomData]) -> dict:
        warnings: list[str] = []
        for room, data in rooms_data.items():
            if not (self.TEMP_CRITICAL[0] <= data.avg_temperature <= self.TEMP_CRITICAL[1]):
                warnings.append(
                    f"{room}: temperature {data.avg_temperature:.1f}C is out of safe range"
                )
            if data.avg_humidity > self.HUMIDITY_CRITICAL_MAX:
                warnings.append(
                    f"{room}: humidity {data.avg_humidity:.1f}% is critically high"
                )
            if data.avg_co2 > self.CO2_CRITICAL_MAX:
                warnings.append(
                    f"{room}: CO2 {data.avg_co2:.0f}ppm is critically high"
                )
        return {"warnings": warnings, "count": len(warnings)}


# ---------------------------------------------------------------------------
# Report generation
# ---------------------------------------------------------------------------

class TelemetryReportGenerator:
    """Loads the JSON report, runs every analytics module and prints a
    formatted console report."""

    def __init__(self, modules: list[BaseAnalyticsModule] | None = None):
        self.modules = modules or [
            EnergyConsumptionModule(),
            ClimateComfortModule(),
            AnomalyDetectorModule(),
        ]

    def load(self, filepath: str) -> dict[str, RoomData]:
        try:
            with open(filepath, "r", encoding="utf-8") as f:
                raw = json.load(f)
        except FileNotFoundError:
            raise SystemExit(f"Error: file '{filepath}' not found. Run the Go gateway first.")
        except json.JSONDecodeError as exc:
            raise SystemExit(f"Error: '{filepath}' is not valid JSON ({exc}).")
        except OSError as exc:
            raise SystemExit(f"Error reading '{filepath}': {exc}")

        rooms_data = {}
        for room, payload in raw.items():
            rooms_data[room] = RoomData(
                room=payload.get("room", room),
                avg_temperature=payload.get("avg_temperature", 0.0),
                avg_humidity=payload.get("avg_humidity", 0.0),
                avg_co2=payload.get("avg_co2", 0.0),
                total_power_kwh=payload.get("total_power_kwh", 0.0),
                reading_count=payload.get("reading_count", 0),
            )
        return rooms_data

    @staticmethod
    def _progress_bar(ratio: float, width: int = 10) -> str:
        ratio = max(0.0, min(1.0, ratio))
        filled = round(ratio * width)
        return f"[{'█' * filled}{'░' * (width - filled)}] {ratio * 100:.0f}%"

    def _print_header(self, title: str) -> None:
        print("\n" + "=" * 60)
        print(f" {title}")
        print("=" * 60)

    def _print_rooms_table(self, rooms_data: dict[str, RoomData]) -> None:
        self._print_header("Room Overview")
        header = f"{'Room':<14}{'Temp C':>10}{'Humidity %':>12}{'CO2 ppm':>10}{'kWh':>10}"
        print(header)
        print("-" * len(header))
        for room, d in rooms_data.items():
            print(
                f"{room:<14}{d.avg_temperature:>10.1f}{d.avg_humidity:>12.1f}"
                f"{d.avg_co2:>10.0f}{d.total_power_kwh:>10.2f}"
            )

    def _print_energy(self, result: dict) -> None:
        self._print_header("Energy Consumption")
        if result["top_room"] is None:
            print("No data available.")
            return
        print(f"Top consumer:     {result['top_room']} ({result['top_room_kwh']} kWh)")
        print(f"Total consumption: {result['total_kwh']} kWh")
        print(f"Estimated cost:    ${result['estimated_cost']}")

    def _print_comfort(self, result: dict) -> None:
        self._print_header("Climate Comfort")
        if not result:
            print("No living-room data available.")
            return
        for room, info in result.items():
            bar = self._progress_bar(info["score_ratio"])
            print(f"{room:<14}{bar}  {info['verdict']}")

    def _print_anomalies(self, result: dict) -> None:
        self._print_header(f"Anomaly Detector ({result['count']} warning(s))")
        if not result["warnings"]:
            print("No critical anomalies detected.")
            return
        for w in result["warnings"]:
            print(f"  ⚠ {w}")

    def run(self, filepath: str) -> None:
        rooms_data = self.load(filepath)
        self._print_rooms_table(rooms_data)

        for module in self.modules:
            result = module.process(rooms_data)
            if isinstance(module, EnergyConsumptionModule):
                self._print_energy(result)
            elif isinstance(module, ClimateComfortModule):
                self._print_comfort(result)
            elif isinstance(module, AnomalyDetectorModule):
                self._print_anomalies(result)

        print("\n" + "=" * 60)
        print(" Report complete")
        print("=" * 60)


def main() -> None:
    filepath = sys.argv[1] if len(sys.argv) > 1 else "telemetry_report.json"
    generator = TelemetryReportGenerator()
    generator.run(filepath)


if __name__ == "__main__":
    main()
