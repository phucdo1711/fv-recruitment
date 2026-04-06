# Ad Performance Aggregator

CLI tool that processes a large CSV dataset (~1GB) of advertising performance records and produces aggregated analytics per campaign.

## Setup

**Requirements:** Go 1.23+

```bash
# Clone and build
git clone <repo-url>
cd ad-aggregator
go build -o ad-aggregator .
```

## Usage

```bash
# Run with default output directory (results/)
./ad-aggregator --input ad_data.csv --output results/

# Or run directly without building
go run . --input ad_data.csv --output results/
```

### Docker

```bash
docker build -t ad-aggregator .
docker run -v $(pwd):/data ad-aggregator --input /data/ad_data.csv --output /data/results/
```

## Output

- `results/top10_ctr.csv` — Top 10 campaigns by highest CTR
- `results/top10_cpa.csv` — Top 10 campaigns by lowest CPA (excludes zero-conversion campaigns)

## Libraries Used

Standard library only — no external dependencies:

- `encoding/csv` — CSV output writing
- `bufio` — buffered I/O with 1MB read buffer
- `sync` — goroutine coordination (WaitGroup, Once)
- `runtime` — CPU count for worker pool sizing
- `sort` — top-10 ranking

## Performance (1GB file, ~20M rows, Apple M3 Pro)

| Metric | Value |
|--------|-------|
| Processing time | **~758ms** |
| Heap in-use | **0.66 MB** |
| Total allocations | 1240 MB (GC'd) |
| Campaigns aggregated | 50 |

## Design Decisions

### Concurrent chunk processing
The file is split into N byte-aligned chunks (1 per CPU core, up to 16). Each goroutine opens its own file descriptor, reads its chunk via `LimitReader`, and builds an independent stats map. Results are merged after all workers complete. Chunk boundaries are pre-aligned to newline positions to avoid partial-line reads.

### Manual byte-level CSV parsing
`encoding/csv` performs per-field quoting/escaping checks that are unnecessary for numeric data. The custom parser splits by comma on raw `[]byte` slices and parses numbers directly from bytes, avoiding string allocation overhead.

### Integer cents for spend
Spend is parsed as integer cents (`"45.50"` → `4550`) and accumulated as `uint64`. This eliminates floating point accumulation errors across millions of additions and guarantees deterministic results regardless of goroutine scheduling or chunk boundaries. Conversion to `float64` happens only once for CPA computation.

### String interning for campaign IDs
With only 50 unique campaign IDs across ~20M rows, each worker maintains an intern pool to deduplicate string allocations.

### Overflow detection
`parseUintBytes` checks for `uint64` overflow before each multiply+add, returning an error instead of silently wrapping.

## Running Tests

```bash
# Run all tests
go test ./aggregator/ -v

# Run a specific test
go test ./aggregator/ -run TestProcessCSV -v
```

### Test Coverage

| Test | What it verifies |
|------|-----------------|
| `TestProcessCSV` | Aggregation correctness with multi-row, multi-campaign data |
| `TestProcessCSV_MissingFile` | Error returned for non-existent input file |
| `TestProcessCSV_MalformedRows` | Bad rows are skipped, valid rows still processed |
| `TestProcessCSV_MissingColumn` | Error returned when required CSV column is absent |
| `TestProcessCSV_ZeroConversions` | CPA is 0 when conversions = 0 |
| `TestProcessCSV_EmptyCampaignID` | Rows with empty campaign_id are skipped |
| `TestProcessCSV_WindowsLineEndings` | Handles `\r\n` line endings correctly |
| `TestProcessCSV_Consistency` | 10 repeated runs produce identical results (concurrency safety) |
| `TestTop10ByCTR` | Results sorted by CTR descending |
| `TestTop10ByLowestCPA` | Zero-conversion campaigns excluded, sorted by CPA ascending |
| `TestWriteCSV` | Output CSV has correct column values and formatting |
| `TestWriteCSV_ZeroConversions` | CPA field is empty when conversions = 0 |
| `TestParseUintBytes` | Uint parser handles valid input and rejects invalid input |
| `TestParseUintBytes_Overflow` | Overflow detection for max uint64 boundary |
| `TestParseSpendCents` | Spend parser converts decimal strings to integer cents |
| `TestSplitFields` | CSV line splitting produces correct fields |

## Benchmark

```bash
go test ./aggregator/ -bench=. -benchmem
```

### Results (100K rows, Apple M3 Pro)

```
BenchmarkProcessCSV-11    96    12355827 ns/op    5873345 B/op    100145 allocs/op
```

- **~12.4ms** per 100K-row file
- **~5.6 MB** allocated per run
- **~100K allocations** per run (dominated by per-line field slices)
