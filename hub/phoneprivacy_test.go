package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func stockReport(t *testing.T) *PrivacyReport {
	t.Helper()
	r := &PrivacyReport{}
	if err := json.Unmarshal(stockAndroid, r); err != nil {
		t.Fatal(err)
	}
	return r
}

func rowOf(t *testing.T, v *privacyView, id string) privacyRow {
	t.Helper()
	i := slices.IndexFunc(v.Rows, func(r privacyRow) bool { return r.ID == id })
	if i < 0 {
		t.Fatalf("no row %s", id)
	}
	return v.Rows[i]
}

// What was measured on Google's own Android: nothing of that can be switched off.
func TestPrivacyOfStockAndroid(t *testing.T) {
	r := stockReport(t)
	v := explain(r, nil, r)
	for _, id := range []string{"location", "nearby", "numbers", "contacts", "apps", "control"} {
		if x := rowOf(t, v, id); x.Level != pvFixed || len(x.Apps) == 0 || x.Stock.Level != pvFixed {
			t.Errorf("%s: level %d, %d apps", id, x.Level, len(x.Apps))
		}
	}
	if x := rowOf(t, v, "microphone"); x.Level != pvStart {
		t.Errorf("the microphone: level %d", x.Level)
	}
	if x := rowOf(t, v, "sms"); x.Level < pvStart || x.Apps[0].What == "" {
		t.Errorf("messages: %+v", x)
	}
	if x := rowOf(t, v, "location"); x.Last == 0 || x.Apps[0].App != "Google Play services" || x.Apps[0].Alone == 0 {
		t.Errorf("where you are: %+v", x.Apps[0])
	}
	if v.Rights < 100 || v.Apps < 30 || v.BuiltIn < 30 || v.Sent == 0 || v.Graphene || v.StockOf != "17" {
		t.Errorf("rights %d, apps %d, built in %d, sent %d", v.Rights, v.Apps, v.BuiltIn, v.Sent)
	}
	for _, j := range v.Jobs {
		if j.Now == "" || j.Stock != j.Now || j.Graph == "" || strings.HasPrefix(j.Now, "com.") {
			t.Errorf("job %+v", j)
		}
		if slices.Contains([]string{"Keyboard", "Assistant", "Finding your place from networks", "Setting the clock", "Checking for internet"}, j.Name) && !j.Google {
			t.Errorf("%s isn't Google's on Google's own Android?", j.Name)
		}
	}
	if len(v.Tips) < 4 || !strings.Contains(v.Tips[len(v.Tips)-1], "Android Auto (where you are, text messages, ") || strings.Contains(v.Tips[len(v.Tips)-1], "Google Messages") {
		t.Errorf("tips: %q", v.Tips)
	}
	for _, x := range v.Rows {
		for _, a := range x.Apps {
			if strings.Contains(a.App, "permissioncontroller") || strings.Contains(a.App, "networkstack") || a.App == strings.ToLower(a.App) {
				t.Errorf("%s: Android's own, or without a name", a.App)
			}
		}
	}
}

// GrapheneOS with Google's apps in a profile of their own: ordinary apps, with what they were given.
func grapheneReport() *PrivacyReport {
	r := &PrivacyReport{V: 1, At: time.Now().UnixMilli()}
	r.Phone.Maker, r.Phone.Model, r.Phone.Android, r.Phone.OS = "Google", "Pixel 9", "17", "grapheneos"
	r.Users = append(r.Users, struct {
		ID   int    `json:"id"`
		Kind string `json:"kind"`
	}{0, "owner"}, struct {
		ID   int    `json:"id"`
		Kind string `json:"kind"`
	}{10, "work"})
	yes := map[string]string{"INTERNET": "given"}
	r.Apps = []privacyApp{
		{ID: "com.google.android.gms", UID: 10201, Rights: []string{"INTERNET", "WAKE_LOCK", "QUERY_ALL_PACKAGES"}, Users: map[string]privacyUse{"10": {Asked: map[string]string{"INTERNET": "given", "READ_CONTACTS": "no", "ACCESS_FINE_LOCATION": "refused"}, Sent: 5e6, SentAlone: 4e6, Got: 1e6}}},
		{ID: "com.android.vending", UID: 10202, Rights: []string{"INTERNET", "QUERY_ALL_PACKAGES"}, Users: map[string]privacyUse{"10": {Asked: yes}}},
		{ID: "com.google.android.apps.maps", Name: "Maps", UID: 10203, Rights: []string{"INTERNET"}, Users: map[string]privacyUse{"0": {Asked: map[string]string{"INTERNET": "refused", "ACCESS_FINE_LOCATION": "you", "READ_CONTACTS": "refused"}, Used: map[string][2]int64{"FINE_LOCATION": {5000, 0}, "READ_CONTACTS": {9000, 0}}}}},
	}
	r.Jobs.Keyboard, r.Jobs.Location = "system", map[string]string{"network": "system"}
	return r
}

func TestPrivacyOfGraphene(t *testing.T) {
	r := grapheneReport()
	v := explain(r, nil, stockReport(t))
	want := map[string]int{"location": pvYou, "contacts": pvAsks, "numbers": pvNone, "sms": pvNone, "control": pvNone, "apps": pvFixed, "screen": pvNone, "passwords": pvNone, "notices": pvNone}
	for id, level := range want {
		if x := rowOf(t, v, id); x.Level != level {
			t.Errorf("%s: level %d, want %d: %+v", id, x.Level, level, x.Apps)
		}
	}
	x := rowOf(t, v, "location")
	if x.Apps[0].App != "Google Maps" || !x.Apps[0].NoNet || x.Apps[0].Front != 5000 || x.Apps[0].In != "" || x.Apps[1].In != "work profile" {
		t.Errorf("where you are: %+v", x.Apps)
	}
	if c := rowOf(t, v, "contacts"); c.Last != 0 {
		t.Errorf("a use from before it was taken back: %+v", c)
	}
	if !v.Graphene || v.Rights != 0 || v.StockR < 100 || v.Sent != 5e6 || v.Traffic[0].App != "Google Play services (work profile)" {
		t.Errorf("got %+v", v.Traffic)
	}
	for _, j := range v.Jobs {
		if j.Google {
			t.Errorf("%s isn't Google's here: %s", j.Name, j.Now)
		}
	}
}

func TestPrivacyChanges(t *testing.T) {
	a, b := grapheneReport(), grapheneReport()
	b.Apps[2].Users["0"].Asked["ACCESS_FINE_LOCATION"] = "refused"
	b.Apps = append(b.Apps, privacyApp{ID: "com.google.android.apps.photos", UID: 10300, Rights: []string{"INTERNET"}, Users: map[string]privacyUse{"0": {Asked: map[string]string{"READ_MEDIA_IMAGES": "you"}}}})
	b.Jobs.Keyboard = "com.google.android.inputmethod.latin"
	got := explain(b, a, a).Changes
	want := []string{"Google Photos is new.", "Where you are: no longer Google Maps.", "Photos and files: now also Google Photos.", "Keyboard: Gboard, before that The phone itself."}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	if c := explain(a, b, a).Changes; !slices.Contains(c, "Google Photos is gone.") || slices.ContainsFunc(c, func(s string) bool { return strings.Contains(s, "no longer Google Photos") }) {
		t.Fatalf("an app that's gone is said once: %q", c)
	}
	if c := explain(a, a, a).Changes; len(c) != 0 {
		t.Fatalf("nothing changed: %q", c)
	}
}

// The phone sends, the owner looks, and an app's token gets nothing back but the short version.
func TestPrivacyCalls(t *testing.T) {
	h := testHub(t)
	dir := t.TempDir()
	h.privacy = newPhonePrivacy(h, dir)
	p := h.privacy
	for i := range 15 {
		r := grapheneReport()
		r.At += int64(i) * 1000
		if err := r.check(time.Now()); err != nil {
			t.Fatal(err)
		}
		if _, _, err := p.add("My phone", r); err != nil {
			t.Fatal(err)
		}
	}
	other := grapheneReport()
	other.Phone.Model = "Pixel Tablet"
	if _, _, err := p.add("My phone", other); err != nil {
		t.Fatal(err)
	}
	p = newPhonePrivacy(h, dir) // after a restart
	if len(p.phones) != 2 || len(p.phones[0].Reports) != privacyReports {
		t.Fatalf("%d phones", len(p.phones))
	}
	v := p.view(p.phones[0].ID, 0)
	if v == nil || len(v.Times) != privacyReports || v.At != v.Times[0] || v.Phone != "Google Pixel 9" || v.Since != v.Times[1] {
		t.Fatalf("got %+v", v)
	}
	if v = p.view(p.phones[0].ID, v.Times[privacyReports-1]); v == nil || v.Since != 0 {
		t.Fatalf("the oldest: %+v", v)
	}
	many := newPhonePrivacy(h, t.TempDir())
	for i := range privacyPhones + 3 {
		r := grapheneReport()
		r.Phone.Model = fmt.Sprint("Phone ", i)
		r.At += int64(i) * 1000
		if _, _, err := many.add("My phone", r); err != nil {
			t.Fatal(err)
		}
	}
	if len(many.phones) != privacyPhones || many.phones[0].Reports[0].Phone.Model != "Phone 3" {
		t.Fatalf("%d phones kept, the first is %s", len(many.phones), many.phones[0].Reports[0].Phone.Model)
	}
	if p.view("nobody", 0) != nil || p.view(p.phones[0].ID, 5) != nil {
		t.Fatal("no such report")
	}
	if fi, err := os.Stat(filepath.Join(dir, "phone-privacy.json")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatal(fi, err)
	}

	for name, spoil := range map[string]func(r *PrivacyReport){
		"a newer app":   func(r *PrivacyReport) { r.V = 2 },
		"no answer":     func(r *PrivacyReport) { r.Phone.Android = "" },
		"stock, no app": func(r *PrivacyReport) { r.Phone.OS, r.Apps = "android", nil },
	} {
		r := grapheneReport()
		spoil(r)
		if r.check(time.Now()) == nil {
			t.Errorf("%s was taken", name)
		}
	}
	r := grapheneReport()
	r.At = 5
	r.Phone.Model = "Pixel\n<b>" + strings.Repeat("x", 300)
	r.Apps = append(r.Apps, privacyApp{ID: "org.example.bank"})
	if err := r.check(time.Now()); err != nil || len(r.Apps) != 3 || strings.Contains(r.Phone.Model, "\n") || len(r.Phone.Model) > 60 || time.Since(time.UnixMilli(r.At)) > time.Minute {
		t.Fatalf("%v: %+v", err, r.Phone)
	}

	req := func(method, path string) *http.Request {
		q, _ := http.NewRequest(method, "http://hub"+path, nil)
		return q
	}
	if !appMay(req("POST", "/api/phoneprivacy")) || appMay(req("GET", "/api/phoneprivacy")) || appMay(req("GET", "/api/phoneprivacy/x")) || appMay(req("DELETE", "/api/phoneprivacy/x")) {
		t.Fatal("an app may send a report, and nothing else")
	}
}
