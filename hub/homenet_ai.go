package main

// What the assistant can do with the home network: look, and wake a computer.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

func homenetTools(*Hub) []*aiTool {
	return []*aiTool{
		{Name: "home_network", Title: "Look at the home network", Level: "auto",
			Desc:   "The internet connection (is it up, how fast, when was it away), the UPS and power cuts, and which devices are at home.",
			Params: obj(map[string]any{"device": strP("Only devices with this in their name")}), Run: aiHomeNet},
		{Name: "wake_device", Title: "Wake a computer", Level: "approve", AutoOK: true, Target: "device",
			Desc:    "Wake a sleeping computer at home over the network. Not for the server itself.",
			Params:  obj(map[string]any{"device": strP("Its name")}, "device"),
			Prepare: aiPrepWake, Run: aiRunWake},
	}
}

func aiHomeNet(_ context.Context, h *Hub, a aiArgs) (string, error) {
	n := h.homenet
	if !n.Enabled() {
		return "", errors.New("Home network is switched off under Settings, Services")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	var b strings.Builder
	want := strings.ToLower(strings.TrimSpace(a.str("device")))
	if want == "" {
		n.sayLine(&b)
		n.sayUPS(&b)
	}
	list := n.deviceList()
	var here, found []string
	for _, d := range list {
		name := n.deviceName(d.ID)
		if d.Here {
			here = append(here, name)
		}
		if want != "" && strings.Contains(strings.ToLower(name+" "+d.Host+" "+d.Maker), want) {
			state := "not seen yet"
			if d.Here {
				state = "at home now"
			} else if !d.Seen.IsZero() {
				state = "last seen " + d.Seen.Local().Format("Mon 2 Jan 15:04")
			}
			found = append(found, strings.TrimSpace(name+" "+d.IP)+": "+state)
		}
	}
	switch {
	case want != "" && len(found) == 0:
		fmt.Fprintf(&b, "No device called %q is known.", want)
	case want != "":
		b.WriteString(strings.Join(found[:min(len(found), 15)], "\n"))
	case len(list) > 0:
		fmt.Fprintf(&b, "Devices: %d here now of %d known: %s.", len(here), len(list), strings.Join(here[:min(len(here), 25)], ", "))
	}
	return strings.TrimSpace(b.String()), nil
}

// sayLine and sayUPS put it into words. With n.mu held.
func (n *HomeNet) sayLine(b *strings.Builder) {
	switch open := n.openAway(); {
	case !n.st.Settings.Watch:
		b.WriteString("Internet: not watched.")
	case open != nil && open.What == "names":
		fmt.Fprintf(b, "Internet: the line is fine, but Pi-hole hasn't found names since %s.", open.From.Local().Format("15:04"))
	case open != nil:
		fmt.Fprintf(b, "Internet: away since %s.", open.From.Local().Format("Mon 15:04"))
	case n.line.looked.IsZero():
		b.WriteString("Internet: not looked yet.")
	default:
		fmt.Fprintf(b, "Internet: fine, answers in %d ms.", n.line.ms)
	}
	times, long := 0, time.Duration(0)
	for _, a := range n.st.Aways {
		if a.What != "names" && n.now().Sub(a.From) < 30*24*time.Hour {
			times++
			long += a.long()
		}
	}
	if times > 0 {
		fmt.Fprintf(b, " Away %s in the last 30 days, %s altogether.", plural(times, "time"), hnLong(long))
	}
	for i := len(n.speeds) - 1; i >= 0; i-- {
		if s := n.speeds[i]; s.Err == "" {
			fmt.Fprintf(b, " Speed on %s: %.0f Mbit/s down, %.0f up.", time.Unix(s.T, 0).Local().Format("Mon 2 Jan 15:04"), s.Down, s.Up)
			break
		}
	}
	b.WriteString("\n")
}

func (n *HomeNet) sayUPS(b *strings.Builder) {
	u := &n.ups
	switch {
	case n.st.Settings.UPS == "":
		return
	case u.err != "":
		fmt.Fprintf(b, "UPS: can't be seen: %s.", u.err)
	case u.now == nil:
		b.WriteString("UPS: not looked yet.")
	default:
		state := "on mains"
		if u.now.onBattery() {
			state = "on battery: the power is away"
		}
		b.WriteString("UPS: " + state)
		if c, ok := u.now.num("battery.charge"); ok {
			fmt.Fprintf(b, ", battery %.0f %%", c)
		}
		if l, ok := u.now.num("battery.runtime"); ok && l > 0 {
			b.WriteString(", lasts " + hnLong(time.Duration(l)*time.Second))
		}
		b.WriteString(".")
	}
	if k := len(n.st.Cuts); k > 0 {
		c := n.st.Cuts[k-1]
		fmt.Fprintf(b, " Last power cut: %s, for %s.", c.From.Local().Format("Mon 2 Jan 15:04"), hnLong(c.long()))
	}
	b.WriteString("\n")
}

// toWake finds the computer somebody means by its name.
func (n *HomeNet) toWake(name string) (string, string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	want, list := hnPlain(name), n.deviceList()
	if want == "" {
		return "", "", errors.New("say which computer")
	}
	var exact, near, star []hnShown
	for _, d := range list {
		if strings.HasPrefix(d.ID, "ip-") {
			continue
		}
		own, host := hnPlain(d.Name), hnPlain(d.Host)
		if d.Wake {
			star = append(star, d)
		}
		if own == want || host == want {
			exact = append(exact, d)
		} else if own != "" && strings.Contains(own, want) || host != "" && strings.Contains(host, want) || d.Wake && own != "" && strings.Contains(want, own) {
			near = append(near, d)
		}
	}
	for _, l := range [][]hnShown{exact, near} {
		if len(l) > 1 {
			if s := slices.DeleteFunc(slices.Clone(l), func(d hnShown) bool { return !d.Wake }); len(s) == 1 {
				l = s
			}
		}
		if len(l) == 1 {
			return l[0].ID, n.deviceName(l[0].ID), nil
		}
		if len(l) > 1 {
			var names []string
			for _, d := range l[:min(len(l), 8)] {
				names = append(names, n.deviceName(d.ID)+" "+d.IP)
			}
			return "", "", fmt.Errorf("more than one fits: %s", strings.Join(names, ", "))
		}
	}
	var names []string
	for _, d := range star {
		names = append(names, n.deviceName(d.ID))
	}
	return "", "", fmt.Errorf("no device is called %q; the ones to wake are: %s", name, cmp.Or(strings.Join(names, ", "), "none yet (Home network, Devices)"))
}

var reHnPlain = regexp.MustCompile(`[^\p{L}\p{N}]+`)

func hnPlain(s string) string {
	return strings.TrimSpace(reHnPlain.ReplaceAllString(strings.ToLower(s), " "))
}

func aiPrepWake(_ context.Context, h *Hub, a aiArgs) (string, string, error) {
	if !h.homenet.Enabled() {
		return "", "", errors.New("Home network is switched off under Settings, Services")
	}
	_, name, err := h.homenet.toWake(a.str("device"))
	if err != nil {
		return "", "", err
	}
	a["device"] = name
	return "Wake " + name, "", nil
}

func aiRunWake(_ context.Context, h *Hub, a aiArgs) (string, error) {
	id, _, err := h.homenet.toWake(a.str("device"))
	if err != nil {
		return "", err
	}
	text, err := h.homenet.wake(id, "the assistant")
	if err != nil {
		return "", err
	}
	return text + " It takes up to a minute or two.", nil
}

var reWakeSay = regexp.MustCompile(`(?i)^(?:please\s+|can you\s+|could you\s+)?(?:wake(?:\s+up)?|(?:turn|switch|power)\s+on)\s+(?:the\s+|my\s+)?(.{2,60}?)(?:\s+up)?(?:\s+please)?\s*[.!?]*$`)

// homenetQuick understands "wake the office PC" without the model, if there is one by exactly that name.
func homenetQuick(_ context.Context, h *Hub, msg string) *aiQuick {
	m := reWakeSay.FindStringSubmatch(strings.TrimSpace(msg))
	if m == nil {
		return nil
	}
	n := h.homenet
	n.mu.Lock()
	defer n.mu.Unlock()
	want := hnPlain(m[1])
	for id, d := range n.st.Devices {
		if d.Wake && !strings.HasPrefix(id, "ip-") && want != "" && (hnPlain(d.Name) == want || d.Name == "" && hnPlain(d.Host) == want) {
			return &aiQuick{Tool: "wake_device", Args: aiArgs{"device": n.deviceName(id)}, Final: true}
		}
	}
	return nil
}
