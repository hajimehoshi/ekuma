// SPDX-License-Identifier: 0BSD
// SPDX-FileCopyrightText: 2026 Hajime Hoshi

package main

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"html/template"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/hajimehoshi/ekuma/_bench/internal/comparison"
)

type timeChart struct {
	Title       string
	Measurement string
	Height      int
	PlotStartX  int
	PlotEndX    int
	PlotStartY  int
	PlotEndY    int
	TickLabelY  int
	Ticks       []timeTick
	Bars        []timeBar
	HasOverflow bool
}

type timeTick struct {
	X     float64
	Label string
}

type timeBar struct {
	Y          int
	Name       string
	ModeSuffix string
	Width      float64
	Ratio      float64
	Label      string
	Baseline   bool
	Overflow   bool
}

func (r *results) timeChart(s suite, engines []string) timeChart {
	const (
		plotStart = 184
		plotEnd   = 576
		plotWidth = plotEnd - plotStart
		rowHeight = 23
	)
	measurement := measuredOn(r)
	plotStartY := 104
	if measurement != "" {
		plotStartY += 24
	}
	firstRowY := plotStartY + 14
	chart := timeChart{
		Title:       s.title,
		Measurement: measurement,
		PlotStartX:  plotStart,
		PlotEndX:    plotEnd,
		PlotStartY:  plotStartY,
		PlotEndY:    firstRowY + rowHeight*len(engines) - rowHeight/2,
		TickLabelY:  plotStartY - 9,
	}
	chart.Height = chart.PlotEndY + 15
	maxRatio := 1.0
	var missing []timeBar
	for _, engine := range engines {
		bar := timeBar{
			Name:     engineTitles[engine],
			Label:    "n/a",
			Baseline: engine == comparison.Baseline,
		}
		for _, suffix := range []string{"(JIT)", "(interpreter)"} {
			if name, ok := strings.CutSuffix(bar.Name, " "+suffix); ok {
				bar.Name = name
				bar.ModeSuffix = suffix
				break
			}
		}
		ratio, paired := r.geomean(engine)
		if paired == 0 || ratio <= 0 || math.IsNaN(ratio) || math.IsInf(ratio, 0) {
			missing = append(missing, bar)
			continue
		}
		bar.Ratio = ratio
		bar.Label = sig3(ratio) + "×"
		if paired < len(r.benchmarks) {
			bar.Label += fmt.Sprintf(" (%d/%d)", paired, len(r.benchmarks))
		}
		maxRatio = max(maxRatio, ratio)
		chart.Bars = append(chart.Bars, bar)
	}
	slices.SortStableFunc(chart.Bars, func(a, b timeBar) int {
		return cmp.Compare(a.Ratio, b.Ratio)
	})
	chart.Bars = append(chart.Bars, missing...)

	axisLimit := math.Inf(1)
	if s.chartLimit > 0 {
		axisLimit = s.chartLimit
	}
	step := timeTickSpacing(min(maxRatio, axisLimit))
	intervals := min(math.Ceil(maxRatio/step), axisLimit/step)
	for tick := range int(intervals) + 1 {
		chart.Ticks = append(chart.Ticks, timeTick{
			X:     plotStart + float64(tick)*plotWidth/intervals,
			Label: strconv.FormatFloat(float64(tick)*step, 'g', 3, 64) + "×",
		})
	}
	for i := range chart.Bars {
		bar := &chart.Bars[i]
		bar.Y = firstRowY + i*rowHeight
		bar.Width = min(bar.Ratio/step, intervals) * plotWidth / intervals
		bar.Overflow = bar.Ratio > axisLimit
		chart.HasOverflow = chart.HasOverflow || bar.Overflow
	}
	if chart.HasOverflow {
		chart.Height += 24
	}
	return chart
}

// timeTickSpacing rounds the interval up to a readable increment.
func timeTickSpacing(maxRatio float64) float64 {
	interval := maxRatio / 5
	decade := math.Pow10(int(math.Floor(math.Log10(interval))))
	for _, multiplier := range []float64{1, 2, 2.5, 5} {
		if step := multiplier * decade; step >= interval {
			return step
		}
	}
	return 10 * decade
}

type chartImage struct {
	title   string
	path    string
	version string
}

func (b *benchmarkResults) writeTimeCharts(dir string) ([]chartImage, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	var images []chartImage
	for _, s := range b.suites {
		chart := b.bySuite[s.name].timeChart(s, b.engines)
		var svg bytes.Buffer
		if err := timeChartTemplate.Execute(&svg, chart); err != nil {
			return nil, err
		}
		path := filepath.Join(dir, s.chartFile)
		if err := os.WriteFile(path, svg.Bytes(), 0o644); err != nil {
			return nil, err
		}
		digest := sha256.Sum256(svg.Bytes())
		images = append(images, chartImage{
			title:   s.title,
			path:    path,
			version: base32.StdEncoding.EncodeToString(digest[:])[:10],
		})
	}
	return images, nil
}

func chartMarkdown(documentPath string, charts []chartImage) (string, error) {
	dir, err := filepath.Abs(filepath.Dir(documentPath))
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for i, chart := range charts {
		p, err := filepath.Rel(dir, chart.path)
		if err != nil {
			return "", err
		}
		src := url.URL{
			Path:     filepath.ToSlash(p),
			RawQuery: "v=" + chart.version,
		}
		if i > 0 {
			out.WriteByte('\n')
		}
		fmt.Fprintf(&out, "![Benchmark time relative to Ekuma in the %s](%s)\n", chart.title, src.String())
	}
	return out.String(), nil
}

var timeChartTemplate = template.Must(template.New("time chart").Parse(`<svg xmlns="http://www.w3.org/2000/svg" width="720" height="{{.Height}}" viewBox="0 0 720 {{.Height}}" role="img" aria-labelledby="title description">
  <title id="title">{{.Title}}</title>
  <desc id="description">Benchmark times relative to Ekuma, ranked from fastest to slowest. Bars start at zero and Ekuma's time is 1×.{{if .HasOverflow}} An arrow marks a time beyond the axis limit.{{end}}{{with .Measurement}} {{.}}{{end}}</desc>
  <rect width="720" height="{{.Height}}" rx="12" fill="#f8fafc" />
  <g font-family="system-ui, sans-serif" fill="#18273a" font-size="14">
    <text x="24" y="36" font-size="22" font-weight="700">{{.Title}}</text>
    <text x="24" y="60"><tspan fill="#475569">Time relative to Ekuma (1×) ·</tspan> <tspan font-weight="700">Shorter is better</tspan></text>
    {{- with .Measurement}}
    <text x="24" y="80" fill="#475569" font-size="13">{{.}}</text>
    {{- end}}
    {{- range .Ticks}}
    <line x1="{{printf "%.2f" .X}}" x2="{{printf "%.2f" .X}}" y1="{{$.PlotStartY}}" y2="{{$.PlotEndY}}" stroke="{{if eq .Label "0×"}}#697d94{{else}}#d6dee8{{end}}" />
    <text x="{{printf "%.2f" .X}}" y="{{$.TickLabelY}}" text-anchor="middle" fill="#475569" font-size="12">{{.Label}}</text>
    {{- end}}
    {{- range .Bars}}
    <g transform="translate(0 {{.Y}})"{{if .Baseline}} font-weight="700"{{end}}>
      <text x="24" y="0" dy="0.35em">{{.Name}}{{with .ModeSuffix}} <tspan fill="#475569" font-size="13">{{.}}</tspan>{{end}}</text>
      {{- if .Ratio}}
      <g fill="{{if .Baseline}}#1677ff{{else}}#72869f{{end}}">
        <rect x="{{$.PlotStartX}}" y="-6" width="{{printf "%.2f" .Width}}" height="12" />
        {{- if .Overflow}}
        <path d="M0 -9 L9 0 L0 9 Z" transform="translate({{$.PlotEndX}} 0)" />
        {{- end}}
      </g>
      {{- end}}
      <text x="598" y="0" dy="0.35em" font-size="13"{{if not .Ratio}} fill="#475569"{{end}}>{{.Label}}</text>
    </g>
    {{- end}}
    {{- if .HasOverflow}}
    <text x="24" y="{{.PlotEndY}}" dy="23" fill="#475569" font-size="13">An arrow marks a time beyond the axis limit.</text>
    {{- end}}
  </g>
</svg>
`))
