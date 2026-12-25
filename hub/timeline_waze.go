package main

// Timeline: the drives in Waze's own data. Waze lets no other app see where you've driven, but
// it sends its users their data as a ZIP, and the account_activity files in it hold the drives of
// the last months, each with its points and their times. A browser that's signed in can bring
// those in; an app's token can't.

import (
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	wazeMaxBody = 64 << 20
	wazeEvery   = 10_000 // ms: one point in ten seconds says enough
	wazeAcc     = 20     // metres; Waze doesn't say
	wazePreview = 6000   // points for the map that asks "is this where you drove?"
)

type wazeDrive struct {
	points []tlPoint
}

// 2026-09-18 18:03:04+00(55.264584 25.179377), with the longitude first. Files made before
// late August 2024 said "UTC" or "GMT" there, with the latitude first.
var reWazePoint = regexp.MustCompile(`(\d{4}-\d\d-\d\d)[ T](\d\d:\d\d:\d\d)(?:\.\d+)?\s*(\+00(?::?00)?|UTC|GMT|Z)?\s*\(\s*(-?\d{1,3}(?:\.\d+)?)[\s,]+(-?\d{1,3}(?:\.\d+)?)\s*\)`)

// parseWaze finds the drives in the "Location details" part of Waze's files. untimed counts the
// drives whose points have no times (some older files), which a timeline can't use. Other parts
// are left alone: a place that was searched for is not one that was visited.
func parseWaze(text string, now time.Time) (drives []wazeDrive, untimed int) {
	in := false
	for line := range strings.Lines(text) {
		line = strings.Trim(line, "\ufeff \t\r\n")
		if head := strings.Trim(line, `", `); head == "" || strings.EqualFold(head, "location details") {
			in = head != ""
			continue
		}
		if !in {
			continue
		}
		var d wazeDrive
		found := reWazePoint.FindAllStringSubmatch(line, -1)
		for _, m := range found {
			at, err := time.Parse(time.DateTime, m[1]+" "+m[2])
			if err != nil {
				continue
			}
			lat, lon := wazeNum(m[5]), wazeNum(m[4])
			if m[3] == "UTC" || m[3] == "GMT" {
				lat, lon = lon, lat
			}
			if p, ok := checkPoint(tlIn{T: at.UnixMilli(), Lat: &lat, Lon: &lon, Acc: wazeAcc}, now); ok {
				d.points = append(d.points, p)
			}
		}
		if len(found) == 0 {
			if strings.Contains(line, "(") && strings.ContainsAny(line, "0123456789") {
				untimed++
			}
			continue
		}
		slices.SortStableFunc(d.points, func(a, b tlPoint) int { return int(a.T - b.T) })
		if d.points = wazeThin(d.points); len(d.points) > 1 {
			drives = append(drives, d)
		}
	}
	slices.SortFunc(drives, func(a, b wazeDrive) int { return int(a.points[0].T - b.points[0].T) })
	return drives, untimed
}

func wazeNum(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

// wazeThin keeps one point in ten seconds, and the last one.
func wazeThin(pts []tlPoint) []tlPoint {
	var out []tlPoint
	for i, p := range pts {
		if n := len(out); n == 0 || p.T-out[n-1].T >= wazeEvery || i == len(pts)-1 && p.T > out[n-1].T {
			out = append(out, p)
		}
	}
	return out
}

// wazePoints are the drives as points for the Timeline. They only fill what it doesn't know: a
// drive the phone has recorded itself isn't drawn twice.
func wazePoints(drives []wazeDrive) []tlIn {
	var out []tlIn
	for _, d := range drives {
		for _, p := range d.points {
			out = append(out, tlIn{T: p.T, Lat: &p.Lat, Lon: &p.Lon, Acc: p.Acc, Via: "Waze", Fill: true})
		}
	}
	return out
}

// wazeView says what a file holds, with the drives as lines for a map.
func (t *Timeline) wazeView(drives []wazeDrive, untimed int) map[string]any {
	all, lines := 0, [][][2]float64{}
	for _, d := range drives {
		all += len(d.points)
	}
	step := max(1, (all+wazePreview-1)/wazePreview)
	fresh, _ := t.put(wazePoints(drives), "", true)
	res := map[string]any{"drives": len(drives), "untimed": untimed, "points": all, "fresh": fresh.Accepted}
	for _, d := range drives {
		var l [][2]float64
		for i, p := range d.points {
			if i%step == 0 || i == len(d.points)-1 {
				l = append(l, [2]float64{round6(p.Lat), round6(p.Lon)})
			}
		}
		lines = append(lines, l)
	}
	if len(drives) > 0 {
		res["first"], res["last"] = drives[0].points[0].T, drives[len(drives)-1].points[0].T
	}
	res["lines"] = lines
	return res
}

// wazeLink drives there with Waze: in the app if it's installed, otherwise on Waze's web map.
func wazeLink(lat, lon float64) string {
	return "https://waze.com/ul?ll=" + url.QueryEscape(fmtCoord(lat)+","+fmtCoord(lon)) + "&navigate=yes"
}
