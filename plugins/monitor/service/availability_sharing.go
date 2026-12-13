package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/ydcloud-dy/opshub/plugins/monitor/model"
)

func (s *AvailabilityService) RotateMetricsToken(ctx context.Context) (string, time.Time, error) {
	token := availabilityToken()
	expires := availabilityNow().Add(365 * 24 * time.Hour)
	hash := sha256.Sum256([]byte(token))
	encoded := hex.EncodeToString(hash[:])
	if e := availabilityLockConfiguration(s.db.WithContext(ctx)); e != nil {
		return "", time.Time{}, e
	}
	e := s.db.WithContext(ctx).Model(&model.AvailabilityRetention{}).Where("id = ?", 1).Updates(map[string]any{"metrics_token_hash": encoded, "metrics_token_expires_at": expires}).Error
	return token, expires, e
}
func (s *AvailabilityService) MetricsTokenAllowed(ctx context.Context, token string) bool {
	if len(token) != 48 {
		return false
	}
	var config model.AvailabilityRetention
	if s.db.WithContext(ctx).First(&config, 1).Error != nil || config.MetricsTokenHash == nil || config.MetricsTokenExpiresAt == nil || !config.MetricsTokenExpiresAt.After(availabilityNow()) {
		return false
	}
	hash := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare([]byte(*config.MetricsTokenHash), []byte(hex.EncodeToString(hash[:]))) == 1
}
func (s *AvailabilityService) Metrics(ctx context.Context) (string, error) {
	rows, e := s.List(ctx, AvailabilityActor{Admin: true})
	if e != nil {
		return "", e
	}
	var b strings.Builder
	defs := [][3]string{{"opshub_availability_status", "Current state: 1 normal, 0 abnormal, 2 pending, 3 maintenance, 4 paused, 5 unknown", "gauge"}, {"opshub_availability_response_seconds", "Last response latency in seconds", "gauge"}, {"opshub_availability_uptime_ratio", "Observed uptime ratio over the last 24 hours", "gauge"}, {"opshub_availability_certificate_days", "Days until certificate expiry", "gauge"}}
	for _, d := range defs {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", d[0], d[1], d[0], d[2])
	}
	for _, m := range rows {
		labels := fmt.Sprintf("monitor_id=%q,name=%s,type=%s", strconv.FormatUint(uint64(m.ID), 10), strconv.Quote(m.Name), strconv.Quote(m.Type))
		state, ok := map[string]int{"normal": 1, "abnormal": 0, "pending": 2, "maintenance": 3, "paused": 4, "unknown": 5}[m.Status]
		if !ok {
			state = 5
		}
		fmt.Fprintf(&b, "opshub_availability_status{%s} %d\n", labels, state)
		if m.ResponseTime != nil {
			fmt.Fprintf(&b, "opshub_availability_response_seconds{%s} %g\n", labels, *m.ResponseTime/1000)
		}
		if m.Stats.Uptime != nil {
			fmt.Fprintf(&b, "opshub_availability_uptime_ratio{%s} %g\n", labels, *m.Stats.Uptime/100)
		}
		if m.SSLExpiry != nil {
			fmt.Fprintf(&b, "opshub_availability_certificate_days{%s} %g\n", labels, m.SSLExpiry.Sub(availabilityNow()).Hours()/24)
		}
	}
	return b.String(), nil
}
func AvailabilityBadge(page *AvailabilityPublicPage, key int) string {
	status, name := page.Status, page.Title
	if key > 0 {
		found := false
		for _, m := range page.Items {
			if m.Key == key {
				status, name = m.Status, m.Name
				found = true
				break
			}
		}
		if !found {
			return ""
		}
	}
	label := map[string]string{"normal": "正常", "abnormal": "异常", "pending": "待确认", "maintenance": "维护", "paused": "暂停", "unknown": "未知"}[status]
	if label == "" {
		label = "未知"
	}
	color := "#909399"
	if status == "normal" {
		color = "#4ba667"
	} else if status == "abnormal" {
		color = "#ef6565"
	}
	if len([]rune(name)) > 20 {
		name = string([]rune(name)[:20])
	}
	width := max(90, len([]rune(name))*14+16)
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="24" role="img" aria-label="%s：%s"><rect width="%d" height="24" fill="#555"/><rect x="%d" width="64" height="24" fill="%s"/><g fill="white" font-family="sans-serif" font-size="12" text-anchor="middle"><text x="%d" y="16">%s</text><text x="%d" y="16">%s</text></g></svg>`, width+64, html.EscapeString(name), label, width, width, color, width/2, html.EscapeString(name), width+32, label)
}

type availabilityRSS struct {
	XMLName xml.Name               `xml:"rss"`
	Version string                 `xml:"version,attr"`
	Channel availabilityRSSChannel `xml:"channel"`
}
type availabilityRSSChannel struct {
	Title       string                `xml:"title"`
	Description string                `xml:"description"`
	Link        string                `xml:"link"`
	Items       []availabilityRSSItem `xml:"item"`
}
type availabilityRSSItem struct {
	Title       string `xml:"title"`
	Description string `xml:"description"`
	GUID        string `xml:"guid"`
	PubDate     string `xml:"pubDate"`
}

func AvailabilityRSS(page *AvailabilityPublicPage, link string) ([]byte, error) {
	channel := availabilityRSSChannel{Title: page.Title, Description: page.Description, Link: link, Items: []availabilityRSSItem{}}
	for _, a := range page.Announcements {
		channel.Items = append(channel.Items, availabilityRSSItem{Title: a.Title, Description: html.EscapeString(a.Content), GUID: "announcement:" + a.ID, PubDate: a.CreatedAt.Format(time.RFC1123Z)})
	}
	for _, m := range page.Items {
		for _, i := range m.Incidents {
			status := "故障中"
			if i.Status == "resolved" {
				status = "已恢复"
			} else if i.Status == "closed" {
				status = "已结束"
			}
			description := "发现时间：" + i.StartedAt.In(time.Local).Format("2006-01-02 15:04:05")
			if i.EndedAt != nil {
				description += "；结束时间：" + i.EndedAt.In(time.Local).Format("2006-01-02 15:04:05")
			}
			channel.Items = append(channel.Items, availabilityRSSItem{Title: m.Name + " · " + status, Description: description, GUID: fmt.Sprintf("%d:%d", m.Key, i.StartedAt.UnixMilli()), PubDate: i.StartedAt.Format(time.RFC1123Z)})
		}
	}
	raw, e := xml.Marshal(availabilityRSS{Version: "2.0", Channel: channel})
	return append([]byte(xml.Header), raw...), e
}
