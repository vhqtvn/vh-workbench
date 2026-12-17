package main

import (
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
)

//go:embed inspector.html
var inspectorHTML string

// usage: trial [-strategy S] [-at N] [-arrived N] [-check latency|position|all] [-html FILE]
//
// The strategy defaults to the content of ./STRATEGY, which is what "the
// current implementation" means in this example.
func main() {
	strategy := flag.String("strategy", "", "refetch | delta | anchored (default: content of ./STRATEGY)")
	at := flag.Int("at", 0, "id of the message at the top of the window before the disconnect; 0 = reading at the end")
	history := flag.Int("history", 100, "messages before the disconnect")
	arrived := flag.Int("arrived", 5, "messages that arrive while disconnected")
	check := flag.String("check", "all", "which requirement decides the exit status: latency | position | all")
	html := flag.String("html", "", "write an interactive inspector of all strategies to this file and exit")
	flag.Parse()

	if *html != "" {
		var all []Trial
		for _, s := range Strategies {
			for pos := 0; pos <= *history-10; pos += 10 {
				all = append(all, Run(s, *history, *arrived, pos))
			}
		}
		data, _ := json.Marshal(all)
		page := strings.Replace(inspectorHTML, "/*DATA*/[]", string(data), 1)
		if err := os.WriteFile(*html, []byte(page), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		fmt.Printf("wrote %s (%d trials)\n", *html, len(all))
		return
	}

	if *strategy == "" {
		b, err := os.ReadFile("STRATEGY")
		if err != nil {
			fmt.Fprintln(os.Stderr, "no -strategy given and no ./STRATEGY file")
			os.Exit(2)
		}
		*strategy = strings.TrimSpace(string(b))
	}
	known := false
	for _, s := range Strategies {
		known = known || string(s) == *strategy
	}
	if !known {
		fmt.Fprintf(os.Stderr, "unknown strategy %q\n", *strategy)
		os.Exit(2)
	}

	t := Run(Strategy(*strategy), *history, *arrived, *at)
	fmt.Print(t)
	ok := true
	if *check == "latency" || *check == "all" {
		fmt.Printf("  latency:  %s\n", verdict(t.LatencyOK))
		ok = ok && t.LatencyOK
	}
	if *check == "position" || *check == "all" {
		what := "reading position kept"
		if t.WasAtEnd {
			what = "newest message visible"
		}
		fmt.Printf("  position: %s (%s)\n", verdict(t.PositionRequirement), what)
		ok = ok && t.PositionRequirement
	}
	if !ok {
		os.Exit(1)
	}
}

func verdict(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}
