package main

// The UPS. It is plugged into one machine, here a NAS, and that one tells the others over the network with
// NUT, the usual program for it (Synology has it built in: Control Panel, Hardware & Power, UPS, "Enable
// network UPS server"). RaidPilot reads along, which takes no password: it says when the power goes, keeps a
// list of the cuts, and shows whether Unraid itself is signed in there. If you want, it shuts Unraid down
// too, through the RaidPilot helper, for those who don't use Unraid's own NUT plugin.
//
// The language is NUT's, from its public description (RFC 9271): a line asked, lines answered.

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	upsPort     = "3493"
	upsLook     = 10 * time.Second
	upsLookBad  = 5 * time.Second
	upsGone     = 30 * time.Second // its server is away while on battery: it was switched off, so the end is near
	upsGoneSay  = 5 * time.Minute
	upsDayParts = 24 * 60
)

var (
	reUPSName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	reUPSHost = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
)

// upsAddr takes 192.168.1.20 or nas.local:3493 and gives it with its port.
func upsAddr(s string) (string, error) {
	s = strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(s), "http://"), "https://")), "/")
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		host, port = s, upsPort
	}
	if k, err := strconv.Atoi(port); err != nil || k < 1 || k > 65535 || !reUPSHost.MatchString(host) {
		return "", errors.New("give the address of the machine the UPS is plugged into, such as 192.168.1.20")
	}
	return net.JoinHostPort(host, port), nil
}

type upsNow struct {
	Name    string
	Names   []string
	Vars    map[string]string
	Clients []string // who is signed in and will be told to shut down
	Counted bool     // the server says who
}

func (u *upsNow) has(word string) bool {
	return slices.Contains(strings.Fields(u.Vars["ups.status"]), word)
}

func (u *upsNow) num(name string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(u.Vars[name]), 64)
	return f, err == nil
}

// onBattery: a test of the battery, which some start by themselves, isn't a power cut.
func (u *upsNow) onBattery() bool { return u.has("OB") && !u.has("CAL") && !u.has("OL") }

// upsAsk reads one UPS. name empty: the one that's there, or the one called "ups" if there are more.
func upsAsk(ctx context.Context, at, name string) (*upsNow, error) {
	ctx, stop := context.WithTimeout(ctx, 6*time.Second)
	defer stop()
	c, err := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp", at)
	host, port, _ := net.SplitHostPort(at)
	if err != nil {
		switch {
		case errors.Is(err, syscall.ECONNREFUSED):
			return nil, fmt.Errorf("%s is there, but its UPS server isn't running: on a Synology, tick “Enable network UPS server”", host)
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, syscall.EHOSTUNREACH), os.IsTimeout(err):
			return nil, fmt.Errorf("%s doesn't answer at port %s: is it on, is that its address, and does its firewall let Unraid in?", host, port)
		}
		return nil, fmt.Errorf("can't reach the UPS server at %s: %w", at, bare(err))
	}
	defer c.Close()
	end, _ := ctx.Deadline()
	_ = c.SetDeadline(end)
	rd := bufio.NewReaderSize(io.LimitReader(c, 1<<20), 4096)
	refused := fmt.Errorf("%s hung up without an answer: it only speaks with devices you allow. On a Synology, add Unraid's address under “Permitted DiskStation Devices”", host)
	line := func() ([]string, error) {
		s, err := rd.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) {
				return nil, refused
			}
			return nil, fmt.Errorf("%s stopped answering", host)
		}
		f := upsWords(s)
		if len(f) == 0 {
			return nil, errors.New("that isn't a UPS server")
		}
		if f[0] == "ERR" {
			return nil, upsErr(strings.Join(f[1:], " "), host)
		}
		return f, nil
	}
	// list asks for a list and gives its lines without what they all begin with.
	list := func(kind string, about ...string) ([][]string, error) {
		ask := append([]string{"LIST", kind}, about...)
		if _, err := io.WriteString(c, strings.Join(ask, " ")+"\n"); err != nil {
			return nil, refused
		}
		f, err := line()
		if err != nil {
			return nil, err
		}
		if len(f) < 3 || f[0] != "BEGIN" || f[1] != "LIST" {
			return nil, fmt.Errorf("what answers at %s isn't a UPS server", at)
		}
		var out [][]string
		for {
			f, err := line()
			if err != nil {
				return nil, err
			}
			if f[0] == "END" {
				return out, nil
			}
			if f[0] == kind && len(f) > len(about)+1 && slices.Equal(f[1:1+len(about)], about) {
				out = append(out, f[len(about)+1:])
			}
		}
	}

	u := &upsNow{Name: name, Vars: map[string]string{}}
	all, err := list("UPS")
	if err != nil {
		return nil, err
	}
	for _, x := range all {
		if reUPSName.MatchString(x[0]) {
			u.Names = append(u.Names, x[0])
		}
	}
	if len(u.Names) == 0 {
		return nil, fmt.Errorf("%s has a UPS server, but no UPS is plugged in", host)
	}
	if name == "" {
		if u.Name = u.Names[0]; slices.Contains(u.Names, "ups") {
			u.Name = "ups"
		}
	} else if !slices.Contains(u.Names, name) {
		return nil, fmt.Errorf("%s has no UPS called “%s”, but: %s", host, name, strings.Join(u.Names, ", "))
	}
	vars, err := list("VAR", u.Name)
	if err != nil {
		return nil, err
	}
	for _, x := range vars {
		if len(x) == 2 && len(u.Vars) < 300 {
			u.Vars[x[0]] = trimRunes(x[1], 200)
		}
	}
	if u.Vars["ups.status"] == "" {
		return nil, fmt.Errorf("%s says nothing about how the UPS is doing", host)
	}
	if who, err := list("CLIENT", u.Name); err == nil { // since NUT 2.6.4
		u.Counted = true
		for _, x := range who {
			if !slices.Contains(u.Clients, x[0]) {
				u.Clients = append(u.Clients, x[0])
			}
		}
	}
	_, _ = io.WriteString(c, "LOGOUT\n")
	return u, nil
}

func upsErr(code, host string) error {
	code, _, _ = strings.Cut(code, " ")
	switch code {
	case "ACCESS-DENIED":
		return fmt.Errorf("%s refuses: it only speaks with devices you allow. On a Synology, add Unraid's address under “Permitted DiskStation Devices”", host)
	case "DATA-STALE", "DRIVER-NOT-CONNECTED":
		return fmt.Errorf("%s has lost contact with the UPS: look at the USB cable between them", host)
	case "UNKNOWN-UPS":
		return fmt.Errorf("%s doesn't know a UPS by that name", host)
	}
	return fmt.Errorf("the UPS server at %s says %s", host, plLine(code, 60))
}

// upsWords takes a line apart: words, or texts in quotes in which \" and \\ stand for themselves.
func upsWords(s string) []string {
	var out []string
	var b strings.Builder
	in, quoted := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && quoted && i+1 < len(s):
			i++
			b.WriteByte(s[i])
		case c == '"':
			quoted, in = !quoted, true
		case !quoted && (c == ' ' || c == '\t' || c == '\r' || c == '\n'):
			if in {
				out = append(out, b.String())
				b.Reset()
				in = false
			}
		default:
			b.WriteByte(c)
			in = true
		}
	}
	if in {
		out = append(out, b.String())
	}
	return out
}

// ---------- watching ----------

type upsPart struct {
	T      int64 `json:"t"`
	Charge int   `json:"c"`
	Load   int   `json:"l"`
	Volts  int   `json:"v,omitempty"`
}

// hnUPS is what is known about the UPS. Its fields are under HomeNet.mu, except the first two.
type hnUPS struct {
	ask  func(ctx context.Context, at, name string) (*upsNow, error)
	shut func() error

	now     *upsNow
	at      time.Time // of now
	err     string
	badFrom time.Time
	badSaid bool
	bats    int // so many times in a row on battery
	batFrom time.Time
	lowSaid bool
	must    int
	shutAt  time.Time
	shutErr string
	old     time.Time // last NUT replace-battery notification
	day     []upsPart
}

func (u *hnUPS) reset() {
	*u = hnUPS{ask: u.ask, shut: u.shut}
}

func (n *HomeNet) lookUPS(ctx context.Context) time.Duration {
	set := n.settings()
	if set.UPS == "" {
		return upsLook
	}
	got, err := n.ups.ask(ctx, set.UPS, set.UPSName)
	if ctx.Err() != nil {
		return upsLook
	}
	return n.upsStep(n.now(), set, got, err)
}

// upsStep takes in one look at the UPS, and says when to look again.
func (n *HomeNet) upsStep(now time.Time, set hnSettings, got *upsNow, err error) time.Duration {
	n.mu.Lock()
	defer n.mu.Unlock()
	u := &n.ups
	if set.UPS != n.st.Settings.UPS || set.UPSName != n.st.Settings.UPSName { // changed meanwhile
		return time.Second
	}
	cut := n.openCut()
	if err != nil {
		if u.err == "" {
			u.badFrom = now
		}
		u.err = err.Error()
		if u.bats >= 2 && cut != nil && now.Sub(u.badFrom) >= upsGone {
			n.upsShut(now, "the machine with the UPS has gone away while the power was off")
			return upsLookBad
		}
		if !u.badSaid && now.Sub(u.badFrom) >= upsGoneSay {
			u.badSaid = true
			L.Warnf(homenetApp, "the UPS: %v", err)
			n.say("WARNING", "RaidPilot can't see the UPS", plUpper(u.err)+". Until that's solved, nothing here notices a power cut.")
		}
		return map[bool]time.Duration{true: upsLookBad, false: upsLook}[u.bats > 0]
	}
	if u.badSaid {
		L.Infof(homenetApp, "the UPS is there again")
	}
	u.now, u.at, u.err, u.badFrom, u.badSaid = got, now, "", time.Time{}, false
	charge, hasCharge := got.num("battery.charge")
	if t := now.Truncate(time.Minute).Unix(); len(u.day) == 0 || u.day[len(u.day)-1].T != t {
		load, _ := got.num("ups.load")
		volts, _ := got.num("input.voltage")
		u.day = lastOf(append(u.day, upsPart{T: t, Charge: int(charge), Load: int(load), Volts: int(volts)}), upsDayParts)
	}
	if n.st.Settings.UPSReplaceNotice && got.has("RB") && now.Sub(u.old) > 7*24*time.Hour {
		u.old = now
		n.say("WARNING", "UPS reported a replace-battery flag", "NUT reported Replace battery (RB). Check the UPS display and manufacturer guidance. This flag alone does not confirm battery wear.")
	}
	if got.has("FSD") {
		if u.must++; u.must >= 2 {
			n.upsShut(now, "the machine with the UPS says that everything has to shut down now")
		}
		return upsLookBad
	}
	if !got.onBattery() {
		u.bats, u.lowSaid, u.must, u.shutAt, u.shutErr = 0, false, 0, time.Time{}, ""
		if cut != nil {
			cut.To = &now
			_ = n.save()
			L.Infof(homenetApp, "the power is back after %s", hnLong(cut.long()))
			text := ""
			if hasCharge {
				text = fmt.Sprintf("The battery is at %.0f %%.", charge)
			}
			n.say("INFO", "The power is back after "+hnLong(cut.long()), text)
		}
		return upsLook
	}
	if u.bats++; u.bats == 1 {
		u.batFrom = now
		return upsLookBad // once can be a flicker
	}
	if cut == nil {
		n.st.Cuts = append(n.st.Cuts, hnAway{From: u.batFrom})
		cut = &n.st.Cuts[len(n.st.Cuts)-1]
		_ = n.save()
		text := []string{}
		if hasCharge {
			text = append(text, fmt.Sprintf("The battery is at %.0f %%", charge))
		}
		if left, ok := got.num("battery.runtime"); ok && left > 0 {
			text = append(text, "it lasts about "+hnLong(time.Duration(left)*time.Second)+" at this load")
		}
		t := plUpper(strings.Join(text, " and ")) + "."
		if set.Shut && set.ShutMinutes > 0 {
			t += " RaidPilot shuts Unraid down in " + plural(set.ShutMinutes, "minute") + " if it stays away."
		}
		L.Warnf(homenetApp, "the power is away: running on battery")
		n.say("ALERT", "The power is away", strings.TrimPrefix(t, "."))
	}
	if hasCharge && (cut.Low == nil || int(charge) < *cut.Low) {
		c := int(charge)
		cut.Low, n.dirty = &c, true
	}
	if got.has("LB") && !u.lowSaid {
		u.lowSaid = true
		L.Warnf(homenetApp, "the UPS's battery is nearly empty")
		n.say("ALERT", "The UPS's battery is nearly empty", "Everything that's plugged into it goes off soon.")
	}
	why := ""
	switch {
	case got.has("LB"):
		why = "the battery is nearly empty"
	case set.ShutMinutes > 0 && now.Sub(u.batFrom) >= time.Duration(set.ShutMinutes)*time.Minute:
		why = "the power has been away for " + hnLong(now.Sub(u.batFrom))
	case set.ShutCharge > 0 && hasCharge && int(charge) <= set.ShutCharge:
		why = fmt.Sprintf("the battery is down to %.0f %%", charge)
	}
	if why == "" {
		u.must = 0
	} else if u.must++; u.must >= 2 { // never because of one odd answer
		n.upsShut(now, why)
	}
	return upsLookBad
}

// upsShut shuts Unraid down, if that was asked for. With n.mu held.
func (n *HomeNet) upsShut(now time.Time, why string) {
	u := &n.ups
	if !n.st.Settings.Shut || !u.shutAt.IsZero() && (u.shutErr == "" && now.Sub(u.shutAt) < 10*time.Minute || now.Sub(u.shutAt) < time.Minute) {
		return
	}
	u.shutAt, u.shutErr = now, ""
	if err := u.shut(); err != nil {
		u.shutErr = err.Error()
		L.Errorf(homenetApp, "Unraid should shut down (%s), but %v", why, err)
		n.say("ALERT", "Unraid could not be shut down", "It should be, because "+why+", but "+u.shutErr+".")
		return
	}
	L.Warnf(homenetApp, "shutting Unraid down: %s", why)
	if c := n.openCut(); c != nil {
		c.Shut = true
	}
	_ = n.save()
	n.say("ALERT", "Unraid is shutting down", plUpper(why)+".")
}

func (n *HomeNet) shutUnraid() error {
	if _, ok := n.h.helper(); !ok {
		return errors.New("the RaidPilot helper isn't running on Unraid (set it up on the Server page)")
	}
	return n.h.hostRequest("shutdown")
}

func (n *HomeNet) openCut() *hnAway {
	if len(n.st.Cuts) > 0 {
		if c := &n.st.Cuts[len(n.st.Cuts)-1]; c.To == nil {
			return c
		}
	}
	return nil
}

func plUpper(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func (u *hnUPS) view() map[string]any {
	out := map[string]any{"err": u.err, "at": u.at, "day": hnItems(u.day), "names": []string{}, "clients": []string{}, "clientsKnown": false}
	if !u.badFrom.IsZero() {
		out["badFrom"] = u.badFrom
	}
	if u.shutErr != "" {
		out["shutErr"] = u.shutErr
	}
	g := u.now
	if g == nil {
		return out
	}
	out["name"], out["names"], out["status"], out["battery"] = g.Name, hnItems(g.Names), g.Vars["ups.status"], g.onBattery()
	out["model"] = strings.TrimSpace(cmp.Or(g.Vars["device.mfr"], g.Vars["ups.mfr"]) + " " + cmp.Or(g.Vars["device.model"], g.Vars["ups.model"]))
	for k, v := range map[string]string{"charge": "battery.charge", "left": "battery.runtime", "load": "ups.load", "volts": "input.voltage", "watts": "ups.realpower"} {
		if f, ok := g.num(v); ok {
			out[k] = f
		}
	}
	if _, ok := out["watts"]; !ok {
		if most, ok := g.num("ups.realpower.nominal"); ok {
			if load, ok := g.num("ups.load"); ok {
				out["watts"] = most * load / 100
			}
		}
	}
	if u.bats > 0 {
		out["since"] = u.batFrom
	}
	if g.Counted {
		out["clients"], out["clientsKnown"] = hnItems(g.Clients), true
	}
	return out
}
