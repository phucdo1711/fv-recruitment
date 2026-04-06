package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/flinters-vietnam/ad-aggregator/aggregator"
)

func main() {
	inputPath := flag.String("input", "", "Path to the input CSV file (required)")
	outputDir := flag.String("output", "results", "Directory for output CSV files")
	flag.Parse()

	if *inputPath == "" {
		fmt.Fprintln(os.Stderr, "error: --input flag is required")
		flag.Usage()
		os.Exit(1)
	}

	// Ensure output directory exists
	if err := os.MkdirAll(*outputDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "error creating output directory: %v\n", err)
		os.Exit(1)
	}

	// Process
	start := time.Now()
	fmt.Printf("Processing %s ...\n", *inputPath)

	stats, err := aggregator.ProcessCSV(*inputPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	elapsed := time.Since(start)
	fmt.Printf("Aggregated %d campaigns in %v\n", len(stats), elapsed)

	// Top 10 CTR
	top10CTR := aggregator.Top10ByCTR(stats)
	ctrPath := filepath.Join(*outputDir, "top10_ctr.csv")
	if err := aggregator.WriteCSV(ctrPath, top10CTR); err != nil {
		fmt.Fprintf(os.Stderr, "error writing CTR results: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Wrote %s (%d rows)\n", ctrPath, len(top10CTR))

	// Top 10 lowest CPA
	top10CPA := aggregator.Top10ByLowestCPA(stats)
	cpaPath := filepath.Join(*outputDir, "top10_cpa.csv")
	if err := aggregator.WriteCSV(cpaPath, top10CPA); err != nil {
		fmt.Fprintf(os.Stderr, "error writing CPA results: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Wrote %s (%d rows)\n", cpaPath, len(top10CPA))

	// Print memory stats
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	fmt.Printf("\nTotal processing time: %v\n", time.Since(start))
	fmt.Printf("Heap in-use: %.2f MB\n", float64(m.HeapInuse)/(1024*1024))
	fmt.Printf("Total allocated: %.2f MB\n", float64(m.TotalAlloc)/(1024*1024))
	fmt.Printf("Sys memory: %.2f MB\n", float64(m.Sys)/(1024*1024))
}
