package e2e

import (
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"see/internal/e2e/process"
)

type reportResourceLegend struct {
	Label string
	Color string
}

type reportProcessResource struct {
	ProcessName        string
	Generation         int
	Path               string
	Samples            int
	Processes          int
	PeakRSS            string
	PeakCPU            string
	AggregateRSSChart  template.HTML
	AggregateCPUChart  template.HTML
	IndividualRSSChart template.HTML
	IndividualCPUChart template.HTML
	AggregateLegend    []reportResourceLegend
	IndividualLegend   []reportResourceLegend
}

type resourceChartPoint struct {
	T float64
	V float64
}

type resourceChartSeries struct {
	Label  string
	Color  string
	Points []resourceChartPoint
}

var resourceChartColors = []string{"#1d5bff", "#119449", "#d97706", "#dc3b42", "#7c3aed", "#0891b2", "#be185d", "#4d7c0f"}

func collectReportResources(runDir string) ([]reportProcessResource, error) {
	processDir := filepath.Join(runDir, "processes")
	var paths []string
	if err := filepath.WalkDir(processDir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".resources.jsonl") {
			paths = append(paths, path)
		}
		return nil
	}); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	sort.Strings(paths)
	out := make([]reportProcessResource, 0, len(paths))
	for _, path := range paths {
		item, err := parseReportResource(runDir, path)
		if err != nil {
			return nil, err
		}
		if item.Path != "" {
			out = append(out, item)
		}
	}
	return out, nil
}

func parseReportResource(runDir, path string) (reportProcessResource, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return reportProcessResource{}, err
	}
	var rows []process.ResourceSample
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var row process.ResourceSample
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return reportProcessResource{}, fmt.Errorf("read resource evidence %s: %w", path, err)
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return reportProcessResource{}, nil
	}
	rel, err := filepath.Rel(runDir, path)
	if err != nil {
		rel = path
	}
	start := rows[0].Time
	aggregateRSS := resourceChartSeries{Label: "process tree", Color: resourceChartColors[0]}
	var aggregateCPU resourceChartSeries
	aggregateCPU.Label = "process tree"
	aggregateCPU.Color = resourceChartColors[0]
	individualRSS := map[int32]*resourceChartSeries{}
	individualCPU := map[int32]*resourceChartSeries{}
	previousCPU := map[string]struct {
		at  int64
		cpu float64
		ok  bool
	}{}
	cpuPoints := map[*resourceChartSeries][]resourceChartPoint{}
	peakRSS := uint64(0)
	peakCPU := 0.0
	individualPIDs := map[int32]bool{}
	aggregateSamples := 0

	addCPU := func(series *resourceChartSeries, key string, row process.ResourceSample) {
		state := previousCPU[key]
		cpu := row.UserCPUSeconds + row.SystemCPUSeconds
		at := row.Time.UnixNano()
		if state.ok && at > state.at {
			elapsed := float64(at-state.at) / float64(1000000000)
			delta := cpu - state.cpu
			if elapsed > 0 && delta >= 0 {
				percent := 100 * delta / elapsed
				cpuPoints[series] = append(cpuPoints[series], resourceChartPoint{T: row.Time.Sub(start).Seconds(), V: percent})
				if row.Aggregate && percent > peakCPU {
					peakCPU = percent
				}
			}
		}
		previousCPU[key] = struct {
			at  int64
			cpu float64
			ok  bool
		}{at: at, cpu: cpu, ok: true}
	}

	for _, row := range rows {
		if row.Aggregate {
			aggregateSamples++
			aggregateRSS.Points = append(aggregateRSS.Points, resourceChartPoint{T: row.Time.Sub(start).Seconds(), V: float64(row.RSSBytes)})
			if row.RSSBytes > peakRSS {
				peakRSS = row.RSSBytes
			}
			addCPU(&aggregateCPU, "aggregate", row)
			continue
		}
		individualPIDs[row.PID] = true
		series := individualRSS[row.PID]
		if series == nil {
			color := resourceChartColors[(len(individualRSS)+1)%len(resourceChartColors)]
			label := row.Executable
			if label == "" {
				label = fmt.Sprintf("pid %d", row.PID)
			} else {
				label = fmt.Sprintf("%s · %d", label, row.PID)
			}
			series = &resourceChartSeries{Label: label, Color: color}
			individualRSS[row.PID] = series
			individualCPU[row.PID] = &resourceChartSeries{Label: label, Color: color}
		}
		series.Points = append(series.Points, resourceChartPoint{T: row.Time.Sub(start).Seconds(), V: float64(row.RSSBytes)})
		addCPU(individualCPU[row.PID], fmt.Sprintf("pid-%d", row.PID), row)
	}
	aggregateCPU.Points = cpuPoints[&aggregateCPU]
	for pid, series := range individualCPU {
		series.Points = cpuPoints[series]
		individualCPU[pid] = series
	}

	orderedRSS := make([]resourceChartSeries, 0, len(individualRSS))
	orderedCPU := make([]resourceChartSeries, 0, len(individualCPU))
	keys := make([]int, 0, len(individualRSS))
	for pid := range individualRSS {
		keys = append(keys, int(pid))
	}
	sort.Ints(keys)
	legend := make([]reportResourceLegend, 0, len(keys))
	for _, key := range keys {
		pid := int32(key)
		rss := individualRSS[pid]
		cpu := individualCPU[pid]
		rss.Points = downsampleResourcePoints(rss.Points, 240)
		cpu.Points = downsampleResourcePoints(cpu.Points, 240)
		orderedRSS = append(orderedRSS, *rss)
		orderedCPU = append(orderedCPU, *cpu)
		legend = append(legend, reportResourceLegend{Label: rss.Label, Color: rss.Color})
	}
	aggregateRSS.Points = downsampleResourcePoints(aggregateRSS.Points, 240)
	aggregateCPU.Points = downsampleResourcePoints(aggregateCPU.Points, 240)

	return reportProcessResource{
		ProcessName:        rows[0].ProcessName,
		Generation:         rows[0].Generation,
		Path:               filepath.ToSlash(rel),
		Samples:            aggregateSamples,
		Processes:          len(individualPIDs),
		PeakRSS:            formatResourceBytes(peakRSS),
		PeakCPU:            fmt.Sprintf("%.1f%%", peakCPU),
		AggregateRSSChart:  renderResourceChart([]resourceChartSeries{aggregateRSS}, formatResourceBytesFloat),
		AggregateCPUChart:  renderResourceChart([]resourceChartSeries{aggregateCPU}, formatResourcePercent),
		IndividualRSSChart: renderResourceChart(orderedRSS, formatResourceBytesFloat),
		IndividualCPUChart: renderResourceChart(orderedCPU, formatResourcePercent),
		AggregateLegend:    []reportResourceLegend{{Label: "process tree", Color: resourceChartColors[0]}},
		IndividualLegend:   legend,
	}, nil
}

func downsampleResourcePoints(points []resourceChartPoint, limit int) []resourceChartPoint {
	if len(points) <= limit || limit < 2 {
		return points
	}
	out := make([]resourceChartPoint, 0, limit)
	for i := 0; i < limit; i++ {
		index := int(math.Round(float64(i) * float64(len(points)-1) / float64(limit-1)))
		out = append(out, points[index])
	}
	return out
}

func renderResourceChart(series []resourceChartSeries, formatValue func(float64) string) template.HTML {
	if len(series) == 0 {
		return ""
	}
	minT, maxT, maxV := math.Inf(1), 0.0, 0.0
	points := 0
	for _, item := range series {
		for _, point := range item.Points {
			points++
			if point.T < minT {
				minT = point.T
			}
			if point.T > maxT {
				maxT = point.T
			}
			if point.V > maxV {
				maxV = point.V
			}
		}
	}
	if points == 0 {
		return ""
	}
	if maxV <= 0 {
		maxV = 1
	}
	width, height, left, right, top, bottom := 360.0, 92.0, 8.0, 8.0, 18.0, 12.0
	x := func(t float64) float64 {
		if maxT <= minT {
			return width / 2
		}
		return left + (t-minT)/(maxT-minT)*(width-left-right)
	}
	y := func(v float64) float64 { return top + (1-v/maxV)*(height-top-bottom) }
	var b strings.Builder
	b.WriteString(`<svg class="resource-svg" viewBox="0 0 360 92" role="img" aria-label="Process resource chart">`)
	b.WriteString(`<line x1="8" y1="80" x2="352" y2="80" stroke="#e5e7eb" stroke-width="1"/>`)
	b.WriteString(`<text x="8" y="12" fill="#90938c" font-size="10">peak ` + html.EscapeString(formatValue(maxV)) + `</text>`)
	for _, item := range series {
		if len(item.Points) == 0 {
			continue
		}
		color := item.Color
		b.WriteString(`<g><title>` + html.EscapeString(item.Label) + `</title>`)
		if len(item.Points) == 1 {
			point := item.Points[0]
			b.WriteString(fmt.Sprintf(`<circle cx="%.1f" cy="%.1f" r="3" fill="%s"/>`, x(point.T), y(point.V), color))
		} else {
			b.WriteString(`<polyline fill="none" stroke="` + color + `" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" points="`)
			for i, point := range item.Points {
				if i != 0 {
					b.WriteByte(' ')
				}
				b.WriteString(fmt.Sprintf("%.1f,%.1f", x(point.T), y(point.V)))
			}
			b.WriteString(`"/>`)
		}
		b.WriteString(`</g>`)
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

func formatResourceBytes(bytes uint64) string {
	return formatResourceBytesFloat(float64(bytes))
}

func formatResourceBytesFloat(bytes float64) string {
	units := []string{"B", "KiB", "MiB", "GiB"}
	value := bytes
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if value >= 100 || unit == 0 {
		return fmt.Sprintf("%.0f %s", value, units[unit])
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}

func formatResourcePercent(percent float64) string {
	return fmt.Sprintf("%.1f%% CPU", percent)
}
