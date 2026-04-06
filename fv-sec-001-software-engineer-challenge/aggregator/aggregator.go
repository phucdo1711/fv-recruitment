package aggregator

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"sort"
	"strconv"
	"sync"
)

// CampaignStats holds aggregated metrics for a single campaign.
// TotalSpendCents stores spend as integer cents to avoid floating point accumulation errors.
type CampaignStats struct {
	CampaignID       string
	TotalImpressions uint64
	TotalClicks      uint64
	TotalSpendCents  uint64
	TotalConversions uint64
	CTR              float64
	CPA              float64
}

// columnIndices stores the position of each required column in the CSV header.
type columnIndices struct {
	campaignID  int
	impressions int
	clicks      int
	spend       int
	conversions int
	numCols     int // minimum number of fields expected per row
}

// chunkResult holds per-worker output.
type chunkResult struct {
	stats       map[string]*CampaignStats
	skippedRows int
}

// ProcessCSV reads the CSV file and returns aggregated campaign stats.
// It splits the file into chunks processed concurrently, using manual byte-level
// parsing to minimize allocations.
func ProcessCSV(inputPath string) ([]CampaignStats, error) {
	fi, err := os.Stat(inputPath)
	if err != nil {
		return nil, fmt.Errorf("opening input file: %w", err)
	}
	fileSize := fi.Size()

	// Read header
	f, err := os.Open(inputPath)
	if err != nil {
		return nil, fmt.Errorf("opening input file: %w", err)
	}
	headerBuf := make([]byte, 4096)
	n, err := f.Read(headerBuf)
	f.Close()
	if err != nil {
		return nil, fmt.Errorf("reading CSV header: %w", err)
	}

	nlIdx := bytes.IndexByte(headerBuf[:n], '\n')
	if nlIdx < 0 {
		return nil, fmt.Errorf("reading CSV header: no newline found")
	}
	headerLine := bytes.TrimRight(headerBuf[:nlIdx], "\r")
	dataStart := int64(nlIdx + 1)

	cols, err := parseHeader(headerLine)
	if err != nil {
		return nil, err
	}

	// Determine concurrency
	numWorkers := runtime.NumCPU()
	dataSize := fileSize - dataStart
	if dataSize < 4*1024*1024 || numWorkers <= 1 {
		numWorkers = 1
	}
	if numWorkers > 16 {
		numWorkers = 16
	}

	// Compute chunk boundaries aligned to newlines
	boundaries := make([]int64, numWorkers+1)
	boundaries[0] = dataStart
	boundaries[numWorkers] = fileSize

	if numWorkers > 1 {
		chunkSize := dataSize / int64(numWorkers)
		bf, err := os.Open(inputPath)
		if err != nil {
			return nil, fmt.Errorf("opening input file for chunking: %w", err)
		}
		scanBuf := make([]byte, 4096)
		for i := 1; i < numWorkers; i++ {
			approx := dataStart + int64(i)*chunkSize
			if approx >= fileSize {
				boundaries[i] = fileSize
				continue
			}
			if _, err := bf.Seek(approx, io.SeekStart); err != nil {
				boundaries[i] = fileSize
				continue
			}
			rn, err := bf.Read(scanBuf)
			if err != nil || rn == 0 {
				boundaries[i] = fileSize
				continue
			}
			idx := bytes.IndexByte(scanBuf[:rn], '\n')
			if idx >= 0 {
				boundaries[i] = approx + int64(idx) + 1
			} else {
				boundaries[i] = fileSize
			}
		}
		bf.Close()
	}

	// Launch workers
	results := make([]chunkResult, numWorkers)
	var wg sync.WaitGroup
	var firstErr error
	var errOnce sync.Once

	for i := 0; i < numWorkers; i++ {
		if boundaries[i] >= boundaries[i+1] {
			continue
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			cr, err := processChunk(inputPath, cols, boundaries[idx], boundaries[idx+1])
			if err != nil {
				errOnce.Do(func() { firstErr = err })
				return
			}
			results[idx] = cr
		}(i)
	}
	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	// Merge per-worker maps
	merged := make(map[string]*CampaignStats)
	totalSkipped := 0
	for _, r := range results {
		totalSkipped += r.skippedRows
		for id, s := range r.stats {
			if m, ok := merged[id]; ok {
				m.TotalImpressions += s.TotalImpressions
				m.TotalClicks += s.TotalClicks
				m.TotalSpendCents += s.TotalSpendCents
				m.TotalConversions += s.TotalConversions
			} else {
				merged[id] = s
			}
		}
	}

	if totalSkipped > 0 {
		fmt.Fprintf(os.Stderr, "warning: skipped %d malformed rows\n", totalSkipped)
	}

	// Compute derived metrics
	out := make([]CampaignStats, 0, len(merged))
	for _, s := range merged {
		if s.TotalImpressions > 0 {
			s.CTR = float64(s.TotalClicks) / float64(s.TotalImpressions)
		}
		if s.TotalConversions > 0 {
			s.CPA = float64(s.TotalSpendCents) / (100.0 * float64(s.TotalConversions))
		}
		out = append(out, *s)
	}
	return out, nil
}

// processChunk reads and aggregates one byte range of the CSV file.
func processChunk(path string, cols columnIndices, start, end int64) (chunkResult, error) {
	f, err := os.Open(path)
	if err != nil {
		return chunkResult{}, err
	}
	defer f.Close()

	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return chunkResult{}, fmt.Errorf("seeking to chunk start: %w", err)
	}
	reader := bufio.NewReaderSize(io.LimitReader(f, end-start), 1024*1024)

	stats := make(map[string]*CampaignStats)
	intern := make(map[string]string)
	fields := make([][]byte, 0, 8)
	skipped := 0

	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			line = trimNewline(line)
			if len(line) > 0 {
				if !parseLine(line, cols, stats, intern, &fields) {
					skipped++
				}
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				return chunkResult{}, fmt.Errorf("reading chunk: %w", readErr)
			}
			break
		}
	}

	return chunkResult{stats: stats, skippedRows: skipped}, nil
}

// parseLine parses one CSV line and accumulates into stats. Returns false if the row was skipped.
// The fields buffer is reused across calls to avoid per-line allocation.
func parseLine(line []byte, cols columnIndices, stats map[string]*CampaignStats, internPool map[string]string, fieldsBuf *[][]byte) bool {
	fields := splitFields(line, *fieldsBuf)
	*fieldsBuf = fields
	if len(fields) < cols.numCols {
		return false
	}

	cid := fields[cols.campaignID]
	if len(cid) == 0 {
		return false
	}

	impressions, ok := parseUintBytes(fields[cols.impressions])
	if !ok {
		return false
	}
	clicks, ok := parseUintBytes(fields[cols.clicks])
	if !ok {
		return false
	}
	spendCents, ok := parseSpendCents(fields[cols.spend])
	if !ok {
		return false
	}
	conversions, ok := parseUintBytes(fields[cols.conversions])
	if !ok {
		return false
	}

	campaignID := internString(internPool, cid)

	s, exists := stats[campaignID]
	if !exists {
		s = &CampaignStats{CampaignID: campaignID}
		stats[campaignID] = s
	}
	s.TotalImpressions += impressions
	s.TotalClicks += clicks
	s.TotalSpendCents += spendCents
	s.TotalConversions += conversions
	return true
}

// Top10ByCTR returns the 10 campaigns with the highest CTR.
func Top10ByCTR(stats []CampaignStats) []CampaignStats {
	sorted := make([]CampaignStats, len(stats))
	copy(sorted, stats)
	// Sort by displayed CTR (4dp) descending, then alphabetically by campaign ID.
	sort.Slice(sorted, func(i, j int) bool {
		ci := math.Round(sorted[i].CTR*10000) / 10000
		cj := math.Round(sorted[j].CTR*10000) / 10000
		if ci != cj {
			return ci > cj
		}
		return sorted[i].CampaignID < sorted[j].CampaignID
	})
	if len(sorted) > 10 {
		sorted = sorted[:10]
	}
	return sorted
}

// Top10ByLowestCPA returns the 10 campaigns with the lowest CPA,
// excluding campaigns with zero conversions.
func Top10ByLowestCPA(stats []CampaignStats) []CampaignStats {
	var withConversions []CampaignStats
	for _, s := range stats {
		if s.TotalConversions > 0 {
			withConversions = append(withConversions, s)
		}
	}
	// Sort by displayed CPA (2dp) ascending, then alphabetically by campaign ID.
	sort.Slice(withConversions, func(i, j int) bool {
		ci := math.Round(withConversions[i].CPA*100) / 100
		cj := math.Round(withConversions[j].CPA*100) / 100
		if ci != cj {
			return ci < cj
		}
		return withConversions[i].CampaignID < withConversions[j].CampaignID
	})
	if len(withConversions) > 10 {
		withConversions = withConversions[:10]
	}
	return withConversions
}

// WriteCSV writes campaign stats to a CSV file in the expected output format.
func WriteCSV(outputPath string, stats []CampaignStats) error {
	f, err := os.Create(outputPath)
	if err != nil {
		return fmt.Errorf("creating output file: %w", err)
	}

	w := csv.NewWriter(f)

	if err := w.Write([]string{
		"campaign_id", "total_impressions", "total_clicks",
		"total_spend", "total_conversions", "CTR", "CPA",
	}); err != nil {
		f.Close()
		return fmt.Errorf("writing header: %w", err)
	}

	for _, s := range stats {
		cpa := fmt.Sprintf("%.2f", s.CPA)
		if s.TotalConversions == 0 {
			cpa = ""
		}

		record := []string{
			s.CampaignID,
			strconv.FormatUint(s.TotalImpressions, 10),
			strconv.FormatUint(s.TotalClicks, 10),
			formatSpendCents(s.TotalSpendCents),
			strconv.FormatUint(s.TotalConversions, 10),
			fmt.Sprintf("%.4f", s.CTR),
			cpa,
		}
		if err := w.Write(record); err != nil {
			f.Close()
			return fmt.Errorf("writing record: %w", err)
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		f.Close()
		return fmt.Errorf("flushing CSV writer: %w", err)
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return fmt.Errorf("syncing output file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("closing output file: %w", err)
	}
	return nil
}
