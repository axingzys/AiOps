package reportpdf

import (
	"fmt"
	"html"
	"html/template"
	"math"
	"strings"

	"github.com/ydcloud-dy/opshub/internal/pkg/docx"
)

// DonutChartSVG generates a clean SVG ring chart with right-side legend.
func DonutChartSVG(title string, segments []docx.ReportChartSegment, centerValue, centerLabel string) template.HTML {
	total := 0
	for _, s := range segments {
		if s.Value > 0 {
			total += s.Value
		}
	}
	var b strings.Builder
	b.WriteString(`<div class="chart-card">`)
	b.WriteString(fmt.Sprintf(`<div class="chart-title">%s</div>`, html.EscapeString(title)))
	b.WriteString(`<div class="chart-body">`)
	b.WriteString(`<svg viewBox="0 0 140 140" width="132" height="132" class="donut-svg">`)
	const r = 48.0
	const cx = 70.0
	const cy = 70.0
	circumference := 2 * math.Pi * r
	if total == 0 {
		b.WriteString(fmt.Sprintf(`<circle cx="%.1f" cy="%.1f" r="%.1f" fill="none" stroke="#E2E8F0" stroke-width="16"/>`, cx, cy, r))
	} else {
		b.WriteString(fmt.Sprintf(`<circle cx="%.1f" cy="%.1f" r="%.1f" fill="none" stroke="#F1F5F9" stroke-width="16"/>`, cx, cy, r))
		offset := 0.0
		for _, seg := range segments {
			if seg.Value <= 0 {
				continue
			}
			dash := circumference * float64(seg.Value) / float64(total)
			color := seg.Color
			if color == "" {
				color = "#2563EB"
			}
			b.WriteString(fmt.Sprintf(
				`<circle cx="%.1f" cy="%.1f" r="%.1f" fill="none" stroke="%s" stroke-width="16" stroke-dasharray="%.2f %.2f" stroke-dashoffset="%.2f" transform="rotate(-90 %.1f %.1f)"/>`,
				cx, cy, r, html.EscapeString(color), dash, circumference-dash, -offset, cx, cy,
			))
			offset += dash
		}
	}
	b.WriteString(fmt.Sprintf(`<text x="70" y="68" text-anchor="middle" font-size="18" font-weight="700" fill="#0F172A">%s</text>`, html.EscapeString(centerValue)))
	b.WriteString(fmt.Sprintf(`<text x="70" y="86" text-anchor="middle" font-size="10" fill="#64748B">%s</text>`, html.EscapeString(centerLabel)))
	b.WriteString(`</svg>`)

	b.WriteString(`<div class="chart-legend">`)
	for _, seg := range segments {
		pct := "0%"
		if total > 0 {
			pct = fmt.Sprintf("%.0f%%", float64(seg.Value)*100/float64(total))
		}
		color := seg.Color
		if color == "" {
			color = "#2563EB"
		}
		b.WriteString(fmt.Sprintf(
			`<div class="legend-row"><span class="legend-dot" style="background:%s"></span><span class="legend-label">%s</span><span class="legend-val">%d (%s)</span></div>`,
			html.EscapeString(color), html.EscapeString(seg.Label), seg.Value, pct,
		))
	}
	b.WriteString(`</div></div></div>`)
	return template.HTML(b.String())
}

// HorizontalBarChartSVG generates a clean horizontal bar chart for risk categories or metrics.
func HorizontalBarChartSVG(title string, items []docx.ReportBarItem, emptyText string) template.HTML {
	var b strings.Builder
	b.WriteString(`<div class="chart-card">`)
	b.WriteString(fmt.Sprintf(`<div class="chart-title">%s</div>`, html.EscapeString(title)))
	if len(items) == 0 {
		b.WriteString(fmt.Sprintf(`<div class="chart-empty">%s</div></div>`, html.EscapeString(emptyText)))
		return template.HTML(b.String())
	}
	maxVal := 0.0
	for _, item := range items {
		if item.Value > maxVal {
			maxVal = item.Value
		}
	}
	if maxVal <= 0 {
		maxVal = 1
	}
	limit := len(items)
	if limit > 6 {
		limit = 6
	}
	rowH := 24
	height := limit*rowH + 10
	b.WriteString(fmt.Sprintf(`<svg viewBox="0 0 360 %d" width="100%%" height="%d" class="bar-svg">`, height, height))
	for i := 0; i < limit; i++ {
		item := items[i]
		y := i*rowH + 14
		barW := 165.0 * (item.Value / maxVal)
		if item.Value > 0 && barW < 4 {
			barW = 4
		}
		color := item.Color
		if color == "" {
			color = "#2563EB"
		}
		label := truncateRunes(item.Label, 10)
		b.WriteString(fmt.Sprintf(`<text x="0" y="%d" font-size="11" fill="#334155">%s</text>`, y, html.EscapeString(label)))
		b.WriteString(fmt.Sprintf(`<rect x="95" y="%d" width="165" height="10" rx="3" fill="#F1F5F9"/>`, y-9))
		b.WriteString(fmt.Sprintf(`<rect x="95" y="%d" width="%.1f" height="10" rx="3" fill="%s"/>`, y-9, barW, html.EscapeString(color)))
		b.WriteString(fmt.Sprintf(`<text x="268" y="%d" font-size="10.5" font-weight="600" fill="#1E293B">%s</text>`, y, html.EscapeString(item.Display)))
	}
	b.WriteString(`</svg></div>`)
	return template.HTML(b.String())
}

// ResourceWaterlineChartSVG plots Top-5 host CPU/Memory/Disk waterlines with 75%/90% thresholds.
func ResourceWaterlineChartSVG(title string, hosts []docx.ReportResourceBar) template.HTML {
	var b strings.Builder
	b.WriteString(`<div class="chart-card">`)
	b.WriteString(fmt.Sprintf(`<div class="chart-title">%s</div>`, html.EscapeString(title)))
	if len(hosts) == 0 {
		b.WriteString(`<div class="chart-empty">暂无主机资源采样数据</div></div>`)
		return template.HTML(b.String())
	}
	limit := len(hosts)
	if limit > 5 {
		limit = 5
	}
	rowH := 28
	height := limit*rowH + 22
	b.WriteString(fmt.Sprintf(`<svg viewBox="0 0 380 %d" width="100%%" height="%d" class="bar-svg">`, height, height))
	// Threshold guides at 75% and 90% within [105, 315] (width 210)
	x75 := 105.0 + 210.0*0.75
	x90 := 105.0 + 210.0*0.90
	b.WriteString(fmt.Sprintf(`<line x1="%.1f" y1="2" x2="%.1f" y2="%d" stroke="#D97706" stroke-width="1" stroke-dasharray="3 2" opacity="0.6"/>`, x75, x75, limit*rowH))
	b.WriteString(fmt.Sprintf(`<line x1="%.1f" y1="2" x2="%.1f" y2="%d" stroke="#DC2626" stroke-width="1" stroke-dasharray="3 2" opacity="0.6"/>`, x90, x90, limit*rowH))
	for i := 0; i < limit; i++ {
		h := hosts[i]
		top := i*rowH + 4
		hostLabel := truncateRunes(h.Host, 14)
		b.WriteString(fmt.Sprintf(`<text x="0" y="%d" font-size="10.5" font-weight="600" fill="#1E293B">%s</text>`, top+14, html.EscapeString(hostLabel)))
		drawWaterline := func(offsetY int, pct float64, baseColor string) {
			w := 210.0 * (clamp(pct, 0, 100) / 100.0)
			if pct > 0 && w < 3 {
				w = 3
			}
			c := baseColor
			if pct >= 90 {
				c = "#DC2626"
			} else if pct >= 75 {
				c = "#D97706"
			}
			b.WriteString(fmt.Sprintf(`<rect x="105" y="%d" width="210" height="5" rx="2" fill="#F1F5F9"/>`, top+offsetY))
			b.WriteString(fmt.Sprintf(`<rect x="105" y="%d" width="%.1f" height="5" rx="2" fill="%s"/>`, top+offsetY, w, c))
		}
		drawWaterline(2, h.CPU, "#2563EB")
		drawWaterline(9, h.Memory, "#0EA5E9")
		drawWaterline(16, h.Disk, "#6366F1")
		peak := math.Max(h.CPU, math.Max(h.Memory, h.Disk))
		b.WriteString(fmt.Sprintf(`<text x="322" y="%d" font-size="10" font-weight="600" fill="#334155">峰值 %.0f%%</text>`, top+14, peak))
	}
	legendY := limit*rowH + 14
	b.WriteString(fmt.Sprintf(`<rect x="105" y="%d" width="8" height="5" rx="1" fill="#2563EB"/><text x="116" y="%d" font-size="9.5" fill="#64748B">CPU</text>`, legendY-5, legendY))
	b.WriteString(fmt.Sprintf(`<rect x="150" y="%d" width="8" height="5" rx="1" fill="#0EA5E9"/><text x="161" y="%d" font-size="9.5" fill="#64748B">内存</text>`, legendY-5, legendY))
	b.WriteString(fmt.Sprintf(`<rect x="195" y="%d" width="8" height="5" rx="1" fill="#6366F1"/><text x="206" y="%d" font-size="9.5" fill="#64748B">磁盘</text>`, legendY-5, legendY))
	b.WriteString(fmt.Sprintf(`<text x="248" y="%d" font-size="9.5" fill="#64748B">虚线: 75%% / 90%%</text>`, legendY))
	b.WriteString(`</svg></div>`)
	return template.HTML(b.String())
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen {
		return string(r)
	}
	if maxLen <= 1 {
		return string(r[:maxLen])
	}
	return string(r[:maxLen-1]) + "…"
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
