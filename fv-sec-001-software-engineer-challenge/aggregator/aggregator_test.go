package aggregator

import (
	"encoding/csv"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const testCSV = `campaign_id,date,impressions,clicks,spend,conversions
CMP001,2025-01-01,12000,300,45.50,12
CMP002,2025-01-01,8000,120,28.00,4
CMP001,2025-01-02,14000,340,48.20,15
CMP003,2025-01-01,5000,60,15.00,3
CMP002,2025-01-02,8500,150,31.00,5
`

func writeTempCSV(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "test.csv")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("writing temp CSV: %v", err)
	}
	return path
}

func TestProcessCSV(t *testing.T) {
	path := writeTempCSV(t, testCSV)
	stats, err := ProcessCSV(path)
	if err != nil {
		t.Fatalf("ProcessCSV: %v", err)
	}

	if len(stats) != 3 {
		t.Fatalf("expected 3 campaigns, got %d", len(stats))
	}

	m := make(map[string]CampaignStats)
	for _, s := range stats {
		m[s.CampaignID] = s
	}

	// CMP001: 12000+14000=26000 impressions, 300+340=640 clicks, 4550+4820=9370 cents, 12+15=27 conversions
	cmp001 := m["CMP001"]
	assertUint64(t, "CMP001 impressions", 26000, cmp001.TotalImpressions)
	assertUint64(t, "CMP001 clicks", 640, cmp001.TotalClicks)
	assertUint64(t, "CMP001 spend cents", 9370, cmp001.TotalSpendCents)
	assertUint64(t, "CMP001 conversions", 27, cmp001.TotalConversions)
	assertFloat64(t, "CMP001 CTR", 640.0/26000.0, cmp001.CTR, 1e-6)
	assertFloat64(t, "CMP001 CPA", 9370.0/100.0/27.0, cmp001.CPA, 1e-6)

	// CMP002: 8000+8500=16500, 120+150=270, 2800+3100=5900 cents, 4+5=9
	cmp002 := m["CMP002"]
	assertUint64(t, "CMP002 impressions", 16500, cmp002.TotalImpressions)
	assertUint64(t, "CMP002 clicks", 270, cmp002.TotalClicks)
	assertUint64(t, "CMP002 spend cents", 5900, cmp002.TotalSpendCents)
	assertUint64(t, "CMP002 conversions", 9, cmp002.TotalConversions)

	// CMP003: single row
	cmp003 := m["CMP003"]
	assertUint64(t, "CMP003 impressions", 5000, cmp003.TotalImpressions)
	assertUint64(t, "CMP003 clicks", 60, cmp003.TotalClicks)
}

func TestProcessCSV_MissingFile(t *testing.T) {
	_, err := ProcessCSV("/nonexistent/file.csv")
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestProcessCSV_MalformedRows(t *testing.T) {
	content := `campaign_id,date,impressions,clicks,spend,conversions
CMP001,2025-01-01,12000,300,45.50,12
CMP002,2025-01-01,bad_number,120,28.00,4
CMP003,2025-01-01,5000,60,15.00,3
`
	path := writeTempCSV(t, content)
	stats, err := ProcessCSV(path)
	if err != nil {
		t.Fatalf("ProcessCSV: %v", err)
	}
	if len(stats) != 2 {
		t.Fatalf("expected 2 campaigns (1 skipped), got %d", len(stats))
	}
}

func TestProcessCSV_MissingColumn(t *testing.T) {
	content := `campaign_id,date,impressions,clicks,spend
CMP001,2025-01-01,12000,300,45.50
`
	path := writeTempCSV(t, content)
	_, err := ProcessCSV(path)
	if err == nil {
		t.Fatal("expected error for missing column")
	}
}

func TestProcessCSV_ZeroConversions(t *testing.T) {
	content := `campaign_id,date,impressions,clicks,spend,conversions
CMP001,2025-01-01,10000,500,100.00,0
`
	path := writeTempCSV(t, content)
	stats, err := ProcessCSV(path)
	if err != nil {
		t.Fatalf("ProcessCSV: %v", err)
	}
	if len(stats) != 1 {
		t.Fatalf("expected 1 campaign, got %d", len(stats))
	}
	if stats[0].CPA != 0 {
		t.Errorf("expected CPA=0 for zero conversions, got %f", stats[0].CPA)
	}
}

func TestProcessCSV_EmptyCampaignID(t *testing.T) {
	content := `campaign_id,date,impressions,clicks,spend,conversions
,2025-01-01,10000,500,100.00,5
CMP001,2025-01-01,10000,500,100.00,5
`
	path := writeTempCSV(t, content)
	stats, err := ProcessCSV(path)
	if err != nil {
		t.Fatalf("ProcessCSV: %v", err)
	}
	if len(stats) != 1 {
		t.Fatalf("expected 1 campaign (empty ID skipped), got %d", len(stats))
	}
}

func TestProcessCSV_WindowsLineEndings(t *testing.T) {
	content := "campaign_id,date,impressions,clicks,spend,conversions\r\nCMP001,2025-01-01,10000,500,100.00,5\r\nCMP002,2025-01-02,20000,600,200.00,10\r\n"
	path := writeTempCSV(t, content)
	stats, err := ProcessCSV(path)
	if err != nil {
		t.Fatalf("ProcessCSV: %v", err)
	}
	if len(stats) != 2 {
		t.Fatalf("expected 2 campaigns, got %d", len(stats))
	}
}

func TestProcessCSV_Consistency(t *testing.T) {
	// Run ProcessCSV multiple times and verify results are identical.
	// This catches concurrency bugs since goroutine scheduling varies.
	path := writeTempCSV(t, testCSV)

	var baseline map[string]CampaignStats
	for i := 0; i < 10; i++ {
		stats, err := ProcessCSV(path)
		if err != nil {
			t.Fatalf("run %d: ProcessCSV: %v", i, err)
		}
		m := make(map[string]CampaignStats)
		for _, s := range stats {
			m[s.CampaignID] = s
		}
		if baseline == nil {
			baseline = m
			continue
		}
		for id, b := range baseline {
			s, ok := m[id]
			if !ok {
				t.Fatalf("run %d: missing campaign %s", i, id)
			}
			if s != b {
				t.Fatalf("run %d: campaign %s mismatch: %+v vs %+v", i, id, s, b)
			}
		}
	}
}

func TestTop10ByCTR(t *testing.T) {
	path := writeTempCSV(t, testCSV)
	stats, _ := ProcessCSV(path)
	top := Top10ByCTR(stats)

	if len(top) != 3 {
		t.Fatalf("expected 3 results (less than 10 campaigns), got %d", len(top))
	}
	for i := 1; i < len(top); i++ {
		if top[i].CTR > top[i-1].CTR {
			t.Errorf("results not sorted by CTR descending at index %d", i)
		}
	}
}

func TestTop10ByLowestCPA(t *testing.T) {
	content := `campaign_id,date,impressions,clicks,spend,conversions
CMP001,2025-01-01,10000,500,100.00,10
CMP002,2025-01-01,10000,500,200.00,10
CMP003,2025-01-01,10000,500,50.00,0
`
	path := writeTempCSV(t, content)
	stats, _ := ProcessCSV(path)
	top := Top10ByLowestCPA(stats)

	if len(top) != 2 {
		t.Fatalf("expected 2 results (CMP003 excluded), got %d", len(top))
	}
	for _, s := range top {
		if s.CampaignID == "CMP003" {
			t.Error("CMP003 should be excluded (zero conversions)")
		}
	}
	if top[0].CPA > top[1].CPA {
		t.Error("results not sorted by CPA ascending")
	}
}

func TestWriteCSV(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "output.csv")

	stats := []CampaignStats{
		{
			CampaignID:       "CMP001",
			TotalImpressions: 26000,
			TotalClicks:      640,
			TotalSpendCents:  9370,
			TotalConversions: 27,
			CTR:              640.0 / 26000.0,
			CPA:              9370.0 / 100.0 / 27.0,
		},
	}

	if err := WriteCSV(outPath, stats); err != nil {
		t.Fatalf("WriteCSV: %v", err)
	}

	reStats, err := readOutputCSV(outPath)
	if err != nil {
		t.Fatalf("re-reading output CSV: %v", err)
	}
	if len(reStats) != 1 {
		t.Fatalf("expected 1 row, got %d", len(reStats))
	}

	// Verify column values
	row := reStats[0]
	if row[0] != "CMP001" {
		t.Errorf("campaign_id: expected CMP001, got %s", row[0])
	}
	if row[1] != "26000" {
		t.Errorf("total_impressions: expected 26000, got %s", row[1])
	}
	if row[3] != "93.70" {
		t.Errorf("total_spend: expected 93.70, got %s", row[3])
	}
	if row[5] != "0.0246" {
		t.Errorf("CTR: expected 0.0246, got %s", row[5])
	}
	if row[6] != "3.47" {
		t.Errorf("CPA: expected 3.47, got %s", row[6])
	}
}

func TestWriteCSV_ZeroConversions(t *testing.T) {
	dir := t.TempDir()
	outPath := filepath.Join(dir, "output.csv")

	stats := []CampaignStats{
		{
			CampaignID:       "CMP001",
			TotalImpressions: 10000,
			TotalClicks:      500,
			TotalSpendCents:  10000,
			TotalConversions: 0,
			CTR:              0.05,
			CPA:              0,
		},
	}

	if err := WriteCSV(outPath, stats); err != nil {
		t.Fatalf("WriteCSV: %v", err)
	}

	rows, err := readOutputCSV(outPath)
	if err != nil {
		t.Fatalf("reading output: %v", err)
	}
	if rows[0][6] != "" {
		t.Errorf("CPA should be empty for zero conversions, got %q", rows[0][6])
	}
}

// --- Byte parser unit tests ---

func TestParseUintBytes(t *testing.T) {
	tests := []struct {
		input    string
		expected uint64
		ok       bool
	}{
		{"0", 0, true},
		{"1", 1, true},
		{"12345", 12345, true},
		{"999999999999", 999999999999, true},
		{"", 0, false},
		{"abc", 0, false},
		{"12.5", 0, false},
		{"-1", 0, false},
	}
	for _, tt := range tests {
		got, ok := parseUintBytes([]byte(tt.input))
		if ok != tt.ok || (ok && got != tt.expected) {
			t.Errorf("parseUintBytes(%q) = (%d, %v), want (%d, %v)", tt.input, got, ok, tt.expected, tt.ok)
		}
	}
}

func TestParseSpendCents(t *testing.T) {
	tests := []struct {
		input    string
		expected uint64
		ok       bool
	}{
		{"0", 0, true},
		{"0.00", 0, true},
		{"45.50", 4550, true},
		{"28.00", 2800, true},
		{"12500.50", 1250050, true},
		{"100", 10000, true},
		{"0.01", 1, true},
		{"0.1", 10, true},
		{"45.", 4500, true},
		{"", 0, false},
		{"abc", 0, false},
		{"12.34.56", 0, false},
		{"12.345", 0, false},  // more than 2 decimal places
		{"-1.00", 0, false},   // negative
	}
	for _, tt := range tests {
		got, ok := parseSpendCents([]byte(tt.input))
		if ok != tt.ok || (ok && got != tt.expected) {
			t.Errorf("parseSpendCents(%q) = (%d, %v), want (%d, %v)", tt.input, got, ok, tt.expected, tt.ok)
		}
	}
}

func TestParseUintBytes_Overflow(t *testing.T) {
	// Largest valid uint64
	_, ok := parseUintBytes([]byte("18446744073709551615"))
	if !ok {
		t.Error("expected max uint64 to parse successfully")
	}
	// One over max uint64
	_, ok = parseUintBytes([]byte("18446744073709551616"))
	if ok {
		t.Error("expected overflow to be detected")
	}
	// Way over
	_, ok = parseUintBytes([]byte("99999999999999999999"))
	if ok {
		t.Error("expected large overflow to be detected")
	}
}

func TestSplitFields(t *testing.T) {
	line := []byte("CMP001,2025-01-01,12000,300,45.50,12")
	fields := splitFields(line, nil)
	if len(fields) != 6 {
		t.Fatalf("expected 6 fields, got %d", len(fields))
	}
	expected := []string{"CMP001", "2025-01-01", "12000", "300", "45.50", "12"}
	for i, exp := range expected {
		if string(fields[i]) != exp {
			t.Errorf("field %d: expected %q, got %q", i, exp, string(fields[i]))
		}
	}
}

func TestProcessCSV_ReorderedColumns(t *testing.T) {
	content := `date,clicks,campaign_id,spend,impressions,conversions
2025-01-01,300,CMP001,45.50,12000,12
2025-01-01,120,CMP002,28.00,8000,4
`
	path := writeTempCSV(t, content)
	stats, err := ProcessCSV(path)
	if err != nil {
		t.Fatalf("ProcessCSV: %v", err)
	}
	if len(stats) != 2 {
		t.Fatalf("expected 2 campaigns, got %d", len(stats))
	}
	m := make(map[string]CampaignStats)
	for _, s := range stats {
		m[s.CampaignID] = s
	}
	assertUint64(t, "CMP001 impressions", 12000, m["CMP001"].TotalImpressions)
	assertUint64(t, "CMP001 clicks", 300, m["CMP001"].TotalClicks)
	assertUint64(t, "CMP001 spend cents", 4550, m["CMP001"].TotalSpendCents)
}

func TestProcessCSV_ExtraColumns(t *testing.T) {
	content := `campaign_id,date,impressions,clicks,spend,conversions,extra_field
CMP001,2025-01-01,12000,300,45.50,12,ignored
CMP002,2025-01-01,8000,120,28.00,4,ignored
`
	path := writeTempCSV(t, content)
	stats, err := ProcessCSV(path)
	if err != nil {
		t.Fatalf("ProcessCSV: %v", err)
	}
	if len(stats) != 2 {
		t.Fatalf("expected 2 campaigns, got %d", len(stats))
	}
}

func TestProcessCSV_LargeFile_MultiWorker(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "large.csv")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("campaign_id,date,impressions,clicks,spend,conversions\n")
	// Write >4MB to trigger multi-worker path
	for i := 0; i < 100000; i++ {
		fmt.Fprintf(f, "CMP%03d,2025-01-01,%d,%d,%.2f,%d\n",
			i%10, 10000+i, 300+i%100, 45.50+float64(i%1000)/100, 12+i%20)
	}
	f.Close()

	stats, err := ProcessCSV(path)
	if err != nil {
		t.Fatalf("ProcessCSV: %v", err)
	}
	if len(stats) != 10 {
		t.Fatalf("expected 10 campaigns, got %d", len(stats))
	}

	// Verify totals are consistent across repeated runs
	toMap := func(s []CampaignStats) map[string]CampaignStats {
		m := make(map[string]CampaignStats)
		for _, cs := range s {
			m[cs.CampaignID] = cs
		}
		return m
	}
	baseline := toMap(stats)
	for run := 1; run <= 5; run++ {
		s2, err := ProcessCSV(path)
		if err != nil {
			t.Fatalf("run %d: %v", run, err)
		}
		m2 := toMap(s2)
		for id, b := range baseline {
			if m2[id] != b {
				t.Fatalf("run %d: campaign %s mismatch", run, id)
			}
		}
	}
}

func TestProcessCSV_NoDateColumn(t *testing.T) {
	content := `campaign_id,impressions,clicks,spend,conversions
CMP001,12000,300,45.50,12
`
	path := writeTempCSV(t, content)
	stats, err := ProcessCSV(path)
	if err != nil {
		t.Fatalf("ProcessCSV should accept CSV without date column: %v", err)
	}
	if len(stats) != 1 {
		t.Fatalf("expected 1 campaign, got %d", len(stats))
	}
	assertUint64(t, "CMP001 impressions", 12000, stats[0].TotalImpressions)
}

// --- Helpers ---

func readOutputCSV(path string) ([][]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	records, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(records) > 0 {
		records = records[1:]
	}
	return records, nil
}

func assertUint64(t *testing.T, name string, expected, got uint64) {
	t.Helper()
	if expected != got {
		t.Errorf("%s: expected %d, got %d", name, expected, got)
	}
}

func assertFloat64(t *testing.T, name string, expected, got, tolerance float64) {
	t.Helper()
	diff := expected - got
	if diff < 0 {
		diff = -diff
	}
	if diff > tolerance {
		t.Errorf("%s: expected %f, got %f (tolerance %f)", name, expected, got, tolerance)
	}
}

// --- Benchmarks ---

func BenchmarkProcessCSV(b *testing.B) {
	path := filepath.Join(b.TempDir(), "bench.csv")
	generateBenchCSV(b, path, 100000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := ProcessCSV(path)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func generateBenchCSV(b *testing.B, path string, rows int) {
	b.Helper()
	f, err := os.Create(path)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()

	f.WriteString("campaign_id,date,impressions,clicks,spend,conversions\n")
	for i := 0; i < rows; i++ {
		cid := i % 50
		fmt.Fprintf(f, "CMP%03d,2025-01-01,%d,%d,%.2f,%d\n",
			cid, 10000+i, 300+i%100, 45.50+float64(i%1000)/100, 12+i%20)
	}
}
