// Package metrics counts what an operator watches the server by, written out in the Prometheus text format with no
// client library: a few counters by label and gauges read when scraped.
package metrics

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"
)

// Counter counts by one label value, empty for a counter without a label.
type Counter struct {
	name, help, label string

	mu     sync.Mutex
	counts map[string]uint64
}

// Add counts one for the label value.
func (c *Counter) Add(value string) {
	c.mu.Lock()
	c.counts[value]++
	c.mu.Unlock()
}

// Inc counts one on a counter without a label.
func (c *Counter) Inc() { c.Add("") }

// Gauge is a value read when scraped, by label value, Label empty and one value under "" for a gauge without.
type Gauge struct {
	Name, Help, Label string
	Values            map[string]float64
}

var (
	mu       sync.Mutex
	counters []*Counter
)

// NewCounter registers a counter, label empty for one without.
func NewCounter(name, help, label string) *Counter {
	c := &Counter{name: name, help: help, label: label, counts: map[string]uint64{}}
	mu.Lock()
	counters = append(counters, c)
	mu.Unlock()

	return c
}

// The counters the server keeps.
var (
	PackagesUploaded = NewCounter("pkgyard_packages_uploaded_total", "Packages uploaded, by format.", "format")
	IndexesPublished = NewCounter("pkgyard_indexes_published_total", "Repository indexes published, by outcome.", "outcome")
)

// Write is the exposition of every counter and of the gauges read for this scrape.
func Write(w io.Writer, gauges ...Gauge) {
	mu.Lock()
	cs := slices.Clone(counters)
	mu.Unlock()

	for _, c := range cs {
		c.mu.Lock()
		counts := maps.Clone(c.counts)
		c.mu.Unlock()

		_, _ = fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", c.name, c.help, c.name)
		if c.label == "" {
			_, _ = fmt.Fprintf(w, "%s %d\n", c.name, counts[""])

			continue
		}

		for _, v := range slices.Sorted(maps.Keys(counts)) {
			_, _ = fmt.Fprintf(w, "%s{%s=%q} %d\n", c.name, c.label, v, counts[v])
		}
	}

	for _, g := range gauges {
		_, _ = fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n", g.Name, g.Help, g.Name)
		for _, v := range slices.Sorted(maps.Keys(g.Values)) {
			if g.Label == "" {
				_, _ = fmt.Fprintf(w, "%s %g\n", g.Name, g.Values[v])

				continue
			}

			_, _ = fmt.Fprintf(w, "%s{%s=%q} %g\n", g.Name, g.Label, v, g.Values[v])
		}
	}
}
