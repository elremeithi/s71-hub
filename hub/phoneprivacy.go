package main

import (
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Phone privacy: what Google's apps on a phone may do and what they did, next to the same phone
// with Google's own Android and with GrapheneOS.
//
// The facts come from the RaidPilot app, which asks Android through Shizuku (PrivacyAudit.java in
// the app). They're about Google's apps only, and never hold names of accounts, Wi-Fi networks or
// other apps. What they mean is worked out here, so the words can get better without a new app.
//
// The column for Google's own Android is measured the same way, on Google's own image of Android 17
// in an emulator, before anyone signed in: stock_android.json. GrapheneOS's is from its documentation.

const (
	phonePrivacy   = "phoneprivacy" // its service id
	privacyReports = 12             // kept for each phone
	privacyPhones  = 10
)

//go:embed stock_android.json
var stockAndroid []byte

// PrivacyReport is what a phone sent. Its shape is the app's: PrivacyAudit.run.
type PrivacyReport struct {
	Install string `json:"install,omitempty"`
	V       int    `json:"v"`
	At      int64  `json:"at"`
	Phone   struct {
		Maker, Model, Android, Patch, OS string
	} `json:"phone"`
	Users []struct {
		ID   int    `json:"id"`
		Kind string `json:"kind"` // owner, work, profile, user
	} `json:"users"`
	Apps     []privacyApp `json:"apps"`
	Jobs     privacyJobs  `json:"jobs"`
	Switches struct {
		Location, WifiScan, BluetoothScan, Supl bool
	} `json:"switches"`
	Accounts int      `json:"accounts"`
	Awake    []string `json:"awake"`
	Others   struct{ Apps, Push, AdvertID int }
	Missing  []string `json:"missing"`
}

type privacyApp struct {
	ID         string                `json:"id"`
	Name       string                `json:"name"`
	Version    string                `json:"version"`
	UID        int                   `json:"uid"`
	System     bool                  `json:"system"`
	Privileged bool                  `json:"privileged"`
	Part       bool                  `json:"part"` // a part of Android that Google signs, not an app of Google's
	From       string                `json:"from"`
	Rights     []string              `json:"rights"`
	Users      map[string]privacyUse `json:"users"`
}

type privacyUse struct {
	Off       bool                `json:"off"`
	Asked     map[string]string   `json:"asked"` // right → who allowed it
	Used      map[string][2]int64 `json:"used"`  // use → last time on the screen, and not
	Got       int64               `json:"got"`
	Sent      int64               `json:"sent"`
	SentAlone int64               `json:"sentAlone"`
}

type privacyJobs struct {
	Assistant     string            `json:"assistant"`
	Keyboard      string            `json:"keyboard"`
	Speech        string            `json:"speech"`
	Autofill      string            `json:"autofill"`
	Passwords     []string          `json:"passwords"`
	Notifications []string          `json:"notifications"`
	Accessibility []string          `json:"accessibility"`
	Location      map[string]string `json:"location"`
	Backup        struct {
		On bool   `json:"on"`
		By string `json:"by"`
	} `json:"backup"`
	Clock string            `json:"clock"`
	Check string            `json:"check"`
	DNS   string            `json:"dns"`
	Roles map[string]string `json:"roles"`
}

// ---------- what it means ----------

// How much of a kind of data Google's apps have, from nothing to what nobody can take back.
const (
	pvNone  = iota // no app of Google's asks for it
	pvAsks         // one would like it, and may not
	pvYou          // you allowed it
	pvStart        // allowed from the start, and you can take it back
	pvFixed        // there's no switch for it
)

// phrases are rights and what they mean, the weightiest first.
type phrases [][2]string

type privacyKind struct {
	id, name, what string
	asks           phrases // what an app asks for, and in words
	rights         phrases // what comes with the phone and has no switch
	extras         phrases // the same, and it only matters with something above it
	uses           []string
	jobs           func(j *privacyJobs) map[string]string // app → what it does with it
	play, none     string                                 // on GrapheneOS, with Google's apps and without
	how            string                                 // to take it back
}

var perApp = "Settings → Apps → the app → Permissions"

var privacyKinds = []privacyKind{
	{id: "location", name: "Where you are", what: "The phone's place, now and all day.",
		asks:   phrases{{"ACCESS_FINE_LOCATION", "exact place"}, {"ACCESS_COARSE_LOCATION", "rough place"}, {"ACCESS_BACKGROUND_LOCATION", "also when it isn't open"}},
		extras: phrases{{"LOCATION_BYPASS", "in an emergency, even with location switched off"}, {"INSTALL_LOCATION_PROVIDER", "works out the place for the other apps"}},
		uses:   []string{"FINE_LOCATION", "COARSE_LOCATION", "MONITOR_LOCATION", "MONITOR_HIGH_POWER_LOCATION"},
		play:   "Only an app you allow it. When other apps ask where you are, Android answers itself, without Google.",
		none:   "Nobody at Google. The phone goes by satellites, and by networks only if you switch that on.",
		how:    "Settings → Location → App permissions. For Google Play services there's no switch on Google's Android: there you can switch off Google Location Accuracy, or location as a whole."},
	{id: "nearby", name: "Networks and devices around you", what: "The Wi-Fi networks and Bluetooth devices around you give away where you are, and who with.",
		asks:   phrases{{"NEARBY_WIFI_DEVICES", "Wi-Fi around you"}, {"BLUETOOTH_SCAN", "Bluetooth around you"}, {"BLUETOOTH_CONNECT", "your Bluetooth devices"}, {"ACCESS_LOCAL_NETWORK", "devices on your home network"}, {"UWB_RANGING", "distance to devices"}},
		rights: phrases{{"READ_WIFI_CREDENTIAL", "passwords of your Wi-Fi networks"}, {"OVERRIDE_WIFI_CONFIG", "changes your Wi-Fi networks"}, {"NETWORK_SCAN", "looks for mobile networks"}},
		uses:   []string{"WIFI_SCAN", "BLUETOOTH_SCAN", "BLUETOOTH_CONNECT", "NEARBY_WIFI_DEVICES", "NEIGHBORING_CELLS", "UWB_RANGING"},
		play:   "Only an app you allow it. Wi-Fi passwords: never.", none: "Nobody at Google.",
		how: perApp + " → Nearby devices. Also Settings → Location → Location services → Wi-Fi scanning and Bluetooth scanning."},
	{id: "numbers", name: "The phone's own numbers", what: "IMEI, serial number and the SIM's numbers never change. Whoever has them knows the phone again after a reset, whatever account it has.",
		asks:   phrases{{"READ_PHONE_NUMBERS", "your phone number"}},
		rights: phrases{{"READ_PRIVILEGED_PHONE_STATE", "IMEI, serial number and SIM"}, {"LOCAL_MAC_ADDRESS", "the network card's address"}, {"USE_ICC_AUTH_WITH_DEVICE_IDENTIFIER", "signs in with the SIM"}},
		uses:   []string{"READ_PHONE_NUMBERS", "READ_DEVICE_IDENTIFIERS", "USE_ICC_AUTH_WITH_DEVICE_IDENTIFIER"},
		play:   "Never. Only parts of the system itself can read them. Your phone number: only an app you allow it.", none: "Nobody at Google.",
		how: "The IMEI and the rest have no switch. " + perApp + " → Phone takes back your number."},
	{id: "sms", name: "Text messages", what: "Reading, receiving and sending them, one-time codes too.",
		asks: phrases{{"READ_SMS", "reads them"}, {"RECEIVE_SMS", "gets them as they arrive"}, {"SEND_SMS", "sends them"}, {"RECEIVE_MMS", "gets picture messages"}, {"RECEIVE_WAP_PUSH", "gets service messages"}},
		uses: []string{"READ_SMS", "RECEIVE_SMS", "RECEIVE_MMS", "SEND_SMS", "READ_ICC_SMS", "READ_RESTRICTED_MESSAGES"},
		play: "Only an app you allow it.", none: "Nobody at Google.", how: perApp + " → SMS. Google's Messages can be replaced under Default apps → SMS app."},
	{id: "calls", name: "Calls", what: "Whom you called, when and for how long.",
		asks:   phrases{{"READ_CALL_LOG", "reads the list of calls"}, {"WRITE_CALL_LOG", "changes it"}, {"PROCESS_OUTGOING_CALLS", "sees whom you call"}, {"CALL_PHONE", "calls"}, {"ANSWER_PHONE_CALLS", "answers"}, {"READ_PHONE_STATE", "knows when you're on the phone"}},
		rights: phrases{{"CONTROL_INCALL_EXPERIENCE", "sees calls and can take them over"}},
		uses:   []string{"READ_CALL_LOG", "WRITE_CALL_LOG"},
		play:   "Only an app you allow it.", none: "Nobody at Google.", how: perApp + " → Call logs and Phone."},
	{id: "contacts", name: "Contacts", what: "Everybody in your address book, including those who never agreed to it.",
		asks: phrases{{"READ_CONTACTS", "reads them"}, {"WRITE_CONTACTS", "changes them"}, {"GET_ACCOUNTS", "sees which accounts the phone has"}},
		uses: []string{"READ_CONTACTS", "WRITE_CONTACTS", "GET_ACCOUNTS"},
		play: "Only an app you allow it, or just the contacts you pick (Contact Scopes).", none: "Nobody at Google.", how: perApp + " → Contacts. What's already in your Google account stays there: Settings → Google → sync."},
	{id: "calendar", name: "Calendar", what: "Your appointments, with whom and where.",
		asks: phrases{{"READ_CALENDAR", "reads it"}, {"WRITE_CALENDAR", "changes it"}}, uses: []string{"READ_CALENDAR", "WRITE_CALENDAR"},
		play: "Only an app you allow it.", none: "Nobody at Google.", how: perApp + " → Calendar."},
	{id: "microphone", name: "Microphone", what: "What's said around the phone.",
		asks:   phrases{{"RECORD_AUDIO", "records"}},
		extras: phrases{{"CAPTURE_AUDIO_HOTWORD", "may listen for its name all the time"}, {"CAPTURE_AUDIO_OUTPUT", "records what the phone plays, calls too"}},
		uses:   []string{"RECORD_AUDIO", "PHONE_CALL_MICROPHONE", "RECORD_AUDIO_HOTWORD", "RECEIVE_AMBIENT_TRIGGER_AUDIO", "RECORD_AUDIO_OUTPUT"},
		play:   "Only an app you allow it. No listening for a name.", none: "Nobody at Google.", how: perApp + " → Microphone. “Hey Google”: Settings → Google → Google Assistant or Gemini."},
	{id: "camera", name: "Camera", what: "Pictures and video.",
		asks: phrases{{"CAMERA", "takes them"}}, extras: phrases{{"SYSTEM_CAMERA", "cameras other apps don't see"}}, uses: []string{"CAMERA", "PHONE_CALL_CAMERA"},
		play: "Only an app you allow it.", none: "Nobody at Google.", how: perApp + " → Camera."},
	{id: "files", name: "Photos and files", what: "What's in the phone's storage, and where your photos were taken.",
		asks:   phrases{{"READ_MEDIA_IMAGES", "photos"}, {"READ_MEDIA_VIDEO", "videos"}, {"READ_MEDIA_AUDIO", "music"}, {"READ_MEDIA_VISUAL_USER_SELECTED", "photos you picked"}, {"READ_EXTERNAL_STORAGE", "files"}, {"WRITE_EXTERNAL_STORAGE", "writes files"}, {"ACCESS_MEDIA_LOCATION", "where photos were taken"}},
		rights: phrases{{"WRITE_MEDIA_STORAGE", "all of the storage"}, {"MANAGE_EXTERNAL_STORAGE", "all files"}},
		uses:   []string{"READ_MEDIA_IMAGES", "READ_MEDIA_VIDEO", "READ_MEDIA_AUDIO", "READ_MEDIA_VISUAL_USER_SELECTED", "READ_EXTERNAL_STORAGE", "WRITE_EXTERNAL_STORAGE", "MANAGE_EXTERNAL_STORAGE", "ACCESS_MEDIA_LOCATION"},
		play:   "Only an app you allow it, or just the files you pick (Storage Scopes).", none: "Nobody at Google.", how: perApp + " → Photos and videos, Music and audio."},
	{id: "body", name: "Movement and health", what: "Steps, whether you walk, drive or sleep, and your heart rate.",
		asks: phrases{{"ACTIVITY_RECOGNITION", "how you move"}, {"BODY_SENSORS", "heart rate"}, {"BODY_SENSORS_BACKGROUND", "heart rate, all day"}},
		uses: []string{"ACTIVITY_RECOGNITION", "BODY_SENSORS", "READ_HEART_RATE"},
		play: "Only an app you allow it. The other motion sensors have a switch of their own.", none: "Nobody at Google.", how: perApp + " → Physical activity, Body sensors."},
	{id: "apps", name: "Your apps and accounts", what: "Your bank, your doctor, dating: which apps you have, and how you use them, says a lot about you.",
		rights: phrases{{"QUERY_ALL_PACKAGES", "a list of all your apps"}, {"PACKAGE_USAGE_STATS", "which you use, when and for how long"}, {"GET_ACCOUNTS_PRIVILEGED", "every account on the phone"}, {"INSTALL_PACKAGES", "installs apps by itself"}, {"DELETE_PACKAGES", "removes them"}},
		uses:   []string{"GET_USAGE_STATS", "LOADER_USAGE_STATS", "QUERY_ALL_PACKAGES"},
		play:   "The list of apps in the same profile, as any app can ask for. How you use them: only if you allow it. Installing: only if you agree each time or for the store.", none: "Nobody at Google.",
		how: "There's no switch for the list. Usage: Settings → Apps → Special app access → Usage access."},
	{id: "screen", name: "Your screen and what you type", what: "A keyboard sees every word. An assistant can be shown what's on the screen.",
		rights: phrases{{"READ_FRAME_BUFFER", "takes pictures of the screen"}, {"CAPTURE_VIDEO_OUTPUT", "records the screen"}, {"CAPTURE_SECURE_VIDEO_OUTPUT", "records what apps hide from recordings"}},
		uses:   []string{"READ_CLIPBOARD", "ASSIST_STRUCTURE", "ASSIST_SCREENSHOT", "PROJECT_MEDIA"},
		jobs: func(j *privacyJobs) map[string]string {
			out := map[string]string{}
			add := func(id, s string) {
				if googles(id) {
					out[id] = strings.TrimPrefix(out[id]+", "+s, ", ")
				}
			}
			add(j.Keyboard, "is your keyboard")
			add(j.Assistant, "is your assistant")
			for _, a := range j.Accessibility {
				add(a, "helps with accessibility, and sees every screen")
			}
			return out
		},
		play: "Only if you pick one of Google's as your keyboard or assistant.", none: "Nobody at Google. The keyboard that comes with it doesn't belong to Google's services.",
		how: "Another keyboard: Settings → System → Keyboard. Assistant: Settings → Apps → Default apps → Digital assistant app."},
	{id: "notices", name: "Your notifications", what: "What every app writes in them: messages, codes, bank transfers.",
		rights: phrases{{"ACCESS_NOTIFICATIONS", "reads those of all apps"}},
		extras: phrases{{"RECEIVE_SENSITIVE_NOTIFICATIONS", "one-time codes too"}},
		uses:   []string{"ACCESS_NOTIFICATIONS"},
		jobs: func(j *privacyJobs) map[string]string {
			out := map[string]string{}
			for _, a := range j.Notifications {
				if googles(a) {
					out[a] = "reads them"
				}
			}
			return out
		},
		play: "Only an app you allow it.", none: "Nobody at Google.", how: "Settings → Apps → Special app access → Device & app notifications."},
	{id: "passwords", name: "Your passwords", what: "The service that fills them in sees where you sign in.",
		jobs: func(j *privacyJobs) map[string]string {
			out := map[string]string{}
			for _, a := range append(slices.Clone(j.Passwords), j.Autofill) {
				if googles(a) {
					out[a] = "fills them in"
				}
			}
			return out
		},
		play: "Only if you pick Google for it.", none: "Nobody at Google.", how: "Settings → Passwords, passkeys & accounts → pick another service, your Vaultwarden through Bitwarden for one."},
	{id: "control", name: "Control over the phone", what: "What Google can do to the phone, not just read from it.",
		rights: phrases{{"MASTER_CLEAR", "erases it"}, {"MODIFY_PHONE_STATE", "controls calls and the mobile network"}, {"WRITE_SECURE_SETTINGS", "changes any setting"}, {"GRANT_RUNTIME_PERMISSIONS", "allows apps things"}, {"REVOKE_RUNTIME_PERMISSIONS", "takes it back"}, {"READ_LOGS", "reads the system's log"}, {"INTERACT_ACROSS_USERS", "reaches into other profiles"}, {"INTERACT_ACROSS_USERS_FULL", "reaches into other profiles"}, {"MANAGE_USERS", "manages profiles"}, {"REBOOT", "restarts it"}, {"RECOVERY", "updates it"}, {"MANAGE_DEVICE_ADMINS", "hands control to a company"}, {"NETWORK_SETTINGS", "changes the network"}, {"CHANGE_COMPONENT_ENABLED_STATE", "switches apps off"}, {"FORCE_STOP_PACKAGES", "stops apps"}, {"BACKUP", "copies what apps keep"}, {"PROVIDE_TRUST_AGENT", "keeps it unlocked"}},
		play:   "None. Google's apps are apps like any other there.", none: "Nobody at Google.", how: "There's no switch for these."},
}

func googles(id string) bool {
	return strings.HasPrefix(id, "com.google.") || id == "com.android.vending" || id == "com.android.chrome" || strings.HasPrefix(id, "com.chrome.") || id == "com.waze" ||
		strings.HasPrefix(id, "com.fitbit.") || strings.HasPrefix(id, "com.nest.")
}

// names of what has none of its own in a report, and shorter ones for the ones you meet often.
var privacyNames = map[string]string{
	"com.google.android.gms": "Google Play services", "com.google.android.gsf": "Google Services Framework", "com.android.vending": "Google Play Store", "com.google.android.googlequicksearchbox": "Google app",
	"com.google.android.as": "Android System Intelligence", "com.google.android.as.oss": "Private Compute Services", "com.google.android.inputmethod.latin": "Gboard", "com.google.android.tts": "Google's speech",
	"com.google.android.apps.nexuslauncher": "Pixel's home screen", "com.google.android.apps.messaging": "Google Messages", "com.google.android.dialer": "Google Phone", "com.google.android.contacts": "Google Contacts",
	"com.google.android.apps.photos": "Google Photos", "com.google.android.apps.maps": "Google Maps", "com.google.android.gm": "Gmail", "com.android.chrome": "Chrome", "com.google.android.youtube": "YouTube",
	"com.google.android.apps.youtube.music": "YouTube Music", "com.google.android.calendar": "Google Calendar", "com.google.android.apps.docs": "Google Drive", "com.google.android.apps.safetyhub": "Personal Safety",
	"com.google.android.apps.wellbeing": "Digital Wellbeing", "com.google.android.apps.restore": "Data transfer", "com.google.android.projection.gearhead": "Android Auto", "com.google.android.apps.bard": "Gemini",
	"com.google.android.settings.intelligence": "Settings search", "com.google.android.partnersetup": "Google Partner Setup", "com.google.android.configupdater": "Config Updater", "com.google.android.feedback": "Google's feedback",
	"com.google.android.apps.pulse": "Google's news feed", "com.google.android.marvin.talkback": "TalkBack", "com.google.android.deskclock": "Google Clock", "com.google.android.verifier": "Android Developer Verifier",
	"com.google.android.odad": "Android's phishing check", "com.google.android.onetimeinitializer": "Google's first start", "com.google.android.gms.supervision": "Family Link",
	"com.google.android.accessibility.switchaccess": "Switch Access", "com.google.android.apps.accessibility.voiceaccess": "Voice Access", "com.google.android.apps.customization.pixel": "Pixel's styles",
	"com.google.android.apps.wallpaper": "Wallpaper", "com.google.android.markup": "Markup", "com.google.android.soundpicker": "Sounds", "com.google.android.telephony.satellite": "Satellite messages",
}

type privacyWho struct {
	App   string `json:"app"`
	What  string `json:"what"`
	Level int    `json:"level"`
	By    string `json:"by,omitempty"` // "you", "role" …
	Front int64  `json:"front"`        // last used with it on the screen
	Alone int64  `json:"alone"`        // and without
	NoNet bool   `json:"noNet"`        // it may not use the network
	In    string `json:"in,omitempty"` // "work profile", when not the owner's
	uses  bool   // it used it at all
}

type privacyRow struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	What  string       `json:"what"`
	Level int          `json:"level"`
	Last  int64        `json:"last"`
	Apps  []privacyWho `json:"apps"`
	Stock *privacyRow  `json:"stock,omitempty"`
	Play  string       `json:"play,omitempty"`
	None  string       `json:"none,omitempty"`
	How   string       `json:"how,omitempty"`
}

func (r *PrivacyReport) name(id string) string {
	if n := privacyNames[id]; n != "" {
		return n
	}
	for _, a := range r.Apps {
		if a.ID == id && a.Name != "" {
			return a.Name
		}
	}
	return strings.TrimPrefix(id, "com.google.android.")
}

func (r *PrivacyReport) in(user string) string {
	for _, u := range r.Users {
		if fmt.Sprint(u.ID) == user {
			return map[string]string{"work": "work profile", "profile": "private space", "user": "another user"}[u.Kind]
		}
	}
	return ""
}

func (a *privacyApp) has(right string) bool { return slices.Contains(a.Rights, right) }

// online says whether an app may use the network. GrapheneOS lets you take that away.
func (a *privacyApp) online(u privacyUse) bool {
	switch u.Asked["INTERNET"] {
	case "no", "refused", "blocked":
		return false
	case "":
		return a.has("INTERNET")
	}
	return true
}

func (r *PrivacyReport) row(k *privacyKind) privacyRow {
	out := privacyRow{ID: k.id, Name: k.name, What: k.what, Apps: []privacyWho{}}
	var jobs map[string]string
	if k.jobs != nil {
		jobs = k.jobs(&r.Jobs)
	}
	for i := range r.Apps {
		a := &r.Apps[i]
		if a.Part {
			continue
		}
		for uid, u := range a.Users {
			if u.Off {
				continue
			}
			w := privacyWho{App: r.name(a.ID), In: r.in(uid), NoNet: !a.online(u)}
			var words []string
			say := func(s string, level int) {
				if s != "" && !slices.Contains(words, s) {
					words = append(words, s)
				}
				w.Level = max(w.Level, level)
			}
			for _, p := range k.asks {
				switch u.Asked[p[0]] {
				case "":
				case "no", "refused", "blocked":
					w.Level = max(w.Level, pvAsks)
				case "you", "once":
					say(p[1], pvYou)
				case "fixed", "policy":
					say(p[1], pvFixed)
				default:
					say(p[1], pvStart)
				}
			}
			for _, p := range k.rights {
				if a.has(p[0]) {
					say(p[1], pvFixed)
				}
			}
			if s := jobs[a.ID]; s != "" && uid == "0" {
				say(s, pvStart)
			}
			for _, p := range k.extras {
				if a.has(p[0]) && w.Level >= pvYou {
					say(p[1], pvNone)
				}
			}
			if slices.Contains(words, "exact place") {
				words = slices.DeleteFunc(words, func(s string) bool { return s == "rough place" })
			}
			for _, op := range k.uses {
				t := u.Used[op]
				w.Front, w.Alone = max(w.Front, t[0]), max(w.Alone, t[1])
			}
			if w.Level < pvYou { // a use that's older than its right, or that needs none
				w.Front, w.Alone = 0, 0
			}
			if w.Level == pvNone {
				continue
			}
			w.What = strings.Join(words, ", ")
			out.Level = max(out.Level, w.Level)
			out.Last = max(out.Last, w.Front, w.Alone)
			out.Apps = append(out.Apps, w)
		}
	}
	slices.SortFunc(out.Apps, func(a, b privacyWho) int {
		return cmp.Or(cmp.Compare(b.Level, a.Level), cmp.Compare(max(b.Front, b.Alone), max(a.Front, a.Alone)), cmp.Compare(a.App, b.App))
	})
	return out
}

// privacyJob is a job of the phone, and who has it.
type privacyJob struct {
	Name   string `json:"name"`
	Why    string `json:"why"`
	Now    string `json:"now"`
	Google bool   `json:"google"`
	Stock  string `json:"stock"`
	Graph  string `json:"graphene"`
}

func (r *PrivacyReport) jobs() (names []privacyJob) {
	j := &r.Jobs
	who := func(id string) (string, bool) {
		switch id {
		case "":
			return "Nobody", false
		case "system":
			return "The phone itself", false
		case "other":
			return "Another app", false
		}
		return r.name(id), googles(id)
	}
	add := func(name, why, now string, google bool, graphene string) {
		names = append(names, privacyJob{Name: name, Why: why, Now: now, Google: google, Graph: graphene})
	}
	one := func(name, why, id, graphene string) { n, g := who(id); add(name, why, n, g, graphene) }
	many := func(name, why string, ids []string, graphene string) {
		var ns []string
		google := false
		for _, id := range ids {
			n, g := who(id)
			google = google || g
			ns = append(ns, n)
		}
		add(name, why, cmp.Or(strings.Join(ns, ", "), "Nobody"), google, graphene)
	}
	graphene := r.Phone.OS == "grapheneos"
	one("Finding your place from networks", "It sends the networks around you to someone who knows where they are.", j.Location["network"], "Off until you switch it on. Then Apple's list, through GrapheneOS's own server.")
	one("Keyboard", "It sees every word you type.", j.Keyboard, "A plain one that comes with it")
	one("Assistant", "It listens, and can be shown the screen.", j.Assistant, "Nobody")
	one("Speech to text", "What you dictate goes through it.", j.Speech, "Nobody")
	many("Passwords", "It knows where you sign in.", slices.Compact(append(slices.Clone(j.Passwords), "")[:len(j.Passwords)]), "Nobody until you pick one")
	many("Reading notifications", "Every message and code that shows up.", j.Notifications, "Nobody")
	n, g := who(j.Backup.By)
	if !j.Backup.On {
		n, g = "Off", false
	}
	add("Phone backup", "Apps' data, settings and call history on someone's servers.", n, g, "Off until you set it up: Seedvault, encrypted, to a place you choose")
	clock := j.Clock
	switch {
	case clock == "" && graphene:
		clock = "GrapheneOS's server"
	case clock == "":
		clock = "Unknown"
	case strings.HasSuffix(clock, "grapheneos.org") || strings.HasSuffix(clock, "grapheneos.network"):
		clock = "GrapheneOS's server"
	case strings.HasSuffix(clock, "android.com") || strings.HasSuffix(clock, "google.com"):
		clock = "Google's server"
	default:
		clock = "Another server"
	}
	add("Setting the clock", "A server learns that the phone is on, and its internet address.", clock, clock == "Google's server", "GrapheneOS's server")
	check := map[string]string{"google": "Google's server", "off": "Off", "other": "Another server"}[j.Check]
	if check == "" {
		check = "Google's server"
		if graphene {
			check = "GrapheneOS's server"
		}
	}
	add("Checking for internet", "Asked at every new network, with your internet address.", check, check == "Google's server", "GrapheneOS's server, or off")
	dns := map[string]string{"google": "Google", "other": "One you chose", "off": "The network you're on"}[j.DNS]
	add("Looking up names of sites", "It sees which sites and services you use.", cmp.Or(dns, "The network you're on"), j.DNS == "google", "The network you're on, or one you choose")
	return names
}

// privacyView is a report, explained.
type privacyView struct {
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	At        int64        `json:"at"`
	Times     []int64      `json:"times"`
	Phone     string       `json:"phone"`
	Android   string       `json:"android"`
	Graphene  bool         `json:"graphene"`
	Apps      int          `json:"apps"`    // of Google's
	BuiltIn   int          `json:"builtIn"` // of those, that came with the phone
	Rights    int          `json:"rights"`  // that apps you install can't have, of Google Play services
	StockR    int          `json:"stockRights"`
	Accounts  int          `json:"accounts"`
	Sent      int64        `json:"sent"`
	SentAlone int64        `json:"sentAlone"`
	Got       int64        `json:"got"`
	Traffic   []privacyNet `json:"traffic"`
	Rows      []privacyRow `json:"rows"`
	Jobs      []privacyJob `json:"jobs"`
	Tips      []string     `json:"tips"`
	Changes   []string     `json:"changes"`
	Since     int64        `json:"since,omitempty"` // the report the changes are from
	Push      int          `json:"push"`
	AdvertID  int          `json:"advertId"`
	Others    int          `json:"others"`
	Missing   []string     `json:"missing"`
	StockOf   string       `json:"stockOf"`
}

type privacyNet struct {
	App       string `json:"app"`
	Sent      int64  `json:"sent"`
	SentAlone int64  `json:"sentAlone"`
	Got       int64  `json:"got"`
}

func (r *PrivacyReport) special() int {
	for _, a := range r.Apps {
		if a.ID == "com.google.android.gms" && a.Privileged {
			n := 0
			for _, p := range a.Rights {
				if !everyApp[p] {
					n++
				}
			}
			return n
		}
	}
	return 0
}

// everyApp are rights that any app gets by asking for them. The others here come only with the phone.
var everyApp = func() map[string]bool {
	out := map[string]bool{}
	for _, p := range strings.Fields(`ACCESS_LOCATION_EXTRA_COMMANDS ACCESS_NETWORK_STATE ACCESS_NOTIFICATION_POLICY ACCESS_WIFI_STATE BLUETOOTH BLUETOOTH_ADMIN BROADCAST_STICKY CALL_COMPANION_APP
CHANGE_NETWORK_STATE CHANGE_WIFI_MULTICAST_STATE CHANGE_WIFI_STATE CREDENTIAL_MANAGER_QUERY_CANDIDATE_CREDENTIALS CREDENTIAL_MANAGER_SET_ALLOWED_PROVIDERS CREDENTIAL_MANAGER_SET_ORIGIN DELIVER_COMPANION_MESSAGES
DETECT_SCREEN_CAPTURE DETECT_SCREEN_RECORDING DISABLE_KEYGUARD ENFORCE_UPDATE_OWNERSHIP EXPAND_STATUS_BAR FLASHLIGHT FOREGROUND_SERVICE FOREGROUND_SERVICE_CAMERA FOREGROUND_SERVICE_CONNECTED_DEVICE
FOREGROUND_SERVICE_DATA_SYNC FOREGROUND_SERVICE_HEALTH FOREGROUND_SERVICE_LOCATION FOREGROUND_SERVICE_MEDIA_PLAYBACK FOREGROUND_SERVICE_MEDIA_PROCESSING FOREGROUND_SERVICE_MEDIA_PROJECTION
FOREGROUND_SERVICE_MICROPHONE FOREGROUND_SERVICE_PHONE_CALL FOREGROUND_SERVICE_REMOTE_MESSAGING FOREGROUND_SERVICE_SPECIAL_USE FOREGROUND_SERVICE_SYSTEM_EXEMPTED GET_PACKAGE_SIZE HIDE_OVERLAY_WINDOWS
HIGH_SAMPLING_RATE_SENSORS INSTALL_SHORTCUT INTERNET KILL_BACKGROUND_PROCESSES MANAGE_OWN_CALLS MODIFY_AUDIO_SETTINGS NFC NFC_PREFERRED_PAYMENT_INFO NFC_TRANSACTION_EVENT PERSISTENT_ACTIVITY QUERY_ALL_PACKAGES
READ_BASIC_PHONE_STATE READ_INSTALL_SESSIONS READ_NEARBY_STREAMING_POLICY READ_SYNC_SETTINGS READ_SYNC_STATS RECEIVE_BOOT_COMPLETED REORDER_TASKS REQUEST_COMPANION_PROFILE_WATCH
REQUEST_COMPANION_RUN_IN_BACKGROUND REQUEST_COMPANION_START_FOREGROUND_SERVICES_FROM_BACKGROUND REQUEST_COMPANION_USE_DATA_IN_BACKGROUND REQUEST_DELETE_PACKAGES REQUEST_IGNORE_BATTERY_OPTIMIZATIONS
REQUEST_OBSERVE_COMPANION_DEVICE_PRESENCE REQUEST_PASSWORD_COMPLEXITY RUN_USER_INITIATED_JOBS SET_ALARM SET_WALLPAPER SET_WALLPAPER_HINTS TRANSMIT_IR UPDATE_PACKAGES_WITHOUT_USER_ACTION USE_BIOMETRIC
USE_FINGERPRINT USE_FULL_SCREEN_INTENT VIBRATE WAKE_LOCK WRITE_SYNC_SETTINGS SCHEDULE_EXACT_ALARM USE_EXACT_ALARM SUBSCRIBED_FEEDS_READ SUBSCRIBED_FEEDS_WRITE READ_USER_DICTIONARY WRITE_USER_DICTIONARY GET_TASKS`) {
		out[p] = true
	}
	return out
}()

func explain(r, before *PrivacyReport, stock *PrivacyReport) *privacyView {
	v := &privacyView{At: r.At, Phone: strings.TrimSpace(r.Phone.Maker + " " + r.Phone.Model), Android: r.Phone.Android, Graphene: r.Phone.OS == "grapheneos", Accounts: r.Accounts, Rights: r.special(), StockR: stock.special(),
		Push: r.Others.Push, AdvertID: r.Others.AdvertID, Others: r.Others.Apps, Missing: []string{}, Tips: []string{}, Changes: []string{}, Traffic: []privacyNet{}, StockOf: stock.Phone.Android}
	for i := range r.Apps {
		a := &r.Apps[i]
		on := false
		for _, u := range a.Users {
			on = on || !u.Off
		}
		if !a.Part && on {
			v.Apps++
			if a.System {
				v.BuiltIn++
			}
		}
	}
	for i := range privacyKinds {
		k := &privacyKinds[i]
		row, st := r.row(k), stock.row(k)
		st.What, st.Name = "", ""
		row.Stock, row.Play, row.None, row.How = &st, k.play, k.none, k.how
		v.Rows = append(v.Rows, row)
	}
	v.Jobs = r.jobs()
	for i, j := range stock.jobs() {
		v.Jobs[i].Stock = j.Now
	}
	v.traffic(r)
	for _, m := range r.Missing {
		switch m {
		case "uses":
			v.Missing = append(v.Missing, "when each right was last used")
		case "traffic":
			v.Missing = append(v.Missing, "how much each app sent")
		case "settings":
			v.Missing = append(v.Missing, "the phone's settings")
		default:
			v.Missing = append(v.Missing, r.name(m))
		}
	}
	v.Tips = r.tips()
	if before != nil {
		v.Since, v.Changes = before.At, r.changes(before)
	}
	return v
}

// traffic adds up what went over the network. Apps that Android runs as one are counted once.
func (v *privacyView) traffic(r *PrivacyReport) {
	seen := map[string]int{}
	for i := range r.Apps {
		a := &r.Apps[i]
		if a.Part {
			continue
		}
		for uid, u := range a.Users {
			if u.Sent+u.Got == 0 {
				continue
			}
			k := uid + "/" + fmt.Sprint(a.UID)
			if at, ok := seen[k]; ok {
				if a.ID == "com.google.android.gms" { // the better known name
					v.Traffic[at].App = r.name(a.ID)
				}
				continue
			}
			seen[k] = len(v.Traffic)
			n := r.name(a.ID)
			if in := r.in(uid); in != "" {
				n += " (" + in + ")"
			}
			v.Traffic = append(v.Traffic, privacyNet{App: n, Sent: u.Sent, SentAlone: u.SentAlone, Got: u.Got})
			v.Sent, v.SentAlone, v.Got = v.Sent+u.Sent, v.SentAlone+u.SentAlone, v.Got+u.Got
		}
	}
	slices.SortFunc(v.Traffic, func(a, b privacyNet) int {
		return cmp.Or(cmp.Compare(b.Sent, a.Sent), cmp.Compare(b.Got, a.Got), cmp.Compare(a.App, b.App))
	})
}

// tips are the changes that bring most on this phone, as it is.
func (r *PrivacyReport) tips() []string {
	out := []string{}
	add := func(when bool, s string) {
		if when {
			out = append(out, s)
		}
	}
	j := &r.Jobs
	add(googles(j.Keyboard), "Your keyboard is Google's and sees every word. Pick another under Settings → System → Keyboard. On GrapheneOS you can also take its network permission away.")
	add(googles(j.Location["network"]) && r.Switches.Location, "Switch off Google Location Accuracy (Settings → Location → Location services). The phone then goes by satellites, which takes longer indoors.")
	add(r.Switches.WifiScan || r.Switches.BluetoothScan, "Switch off Wi-Fi scanning and Bluetooth scanning (Settings → Location → Location services). They look for networks even while Wi-Fi is off.")
	add(googles(j.Assistant), "Take the assistant's job away if you don't use it: Settings → Apps → Default apps → Digital assistant app → None.")
	google := googles(j.Autofill)
	for _, p := range j.Passwords {
		google = google || googles(p)
	}
	add(google, "Google fills in your passwords. The Bitwarden app with the Vaultwarden in RaidPilot can do that instead: Settings → Passwords, passkeys & accounts.")
	add(googles(j.Backup.By) && j.Backup.On, "The phone's backup goes to Google (Settings → System → Backup). Its content is locked with your screen lock, but which apps you have isn't.")
	add(r.Others.AdvertID > 0, fmt.Sprintf("%d of your other apps may read the advertising ID. Delete it: Settings → Google → All services → Ads.", r.Others.AdvertID))
	// What an app of Google's may do and hasn't done, as far as Android remembers.
	idle := map[string][]string{}
	needs := map[string]bool{r.name("com.google.android.gms"): true, r.name(j.Roles["SMS"]): true, r.name(j.Roles["DIALER"]): true} // no switch, or it can't do its job without
	for i := range privacyKinds {
		k := &privacyKinds[i]
		if k.asks == nil {
			continue
		}
		for _, w := range r.row(k).Apps {
			if (w.Level == pvYou || w.Level == pvStart) && w.Front+w.Alone == 0 && !needs[w.App] && w.In == "" && slices.Contains([]string{"location", "sms", "calls", "contacts", "calendar", "microphone", "camera"}, k.id) {
				idle[w.App] = append(idle[w.App], strings.ToLower(k.name))
			}
		}
	}
	most := slices.SortedFunc(keysOf(idle), func(a, b string) int { return cmp.Or(len(idle[b])-len(idle[a]), strings.Compare(a, b)) })
	var said []string
	for _, a := range most[:min(4, len(most))] {
		said = append(said, a+" ("+strings.Join(idle[a], ", ")+")")
	}
	add(len(said) > 0 && !slices.Contains(r.Missing, "uses"), "Allowed, but not used lately, so you can take it back: "+strings.Join(said, "; ")+". Settings → Apps → the app → Permissions.")
	return out
}

// changes says what's different from the report before.
func (r *PrivacyReport) changes(before *PrivacyReport) []string {
	out := []string{}
	apps := func(x *PrivacyReport) map[string]*privacyApp {
		m := map[string]*privacyApp{}
		for i := range x.Apps {
			if a := &x.Apps[i]; !a.Part && len(a.Users) > 0 {
				m[a.ID] = a
			}
		}
		return m
	}
	now, was := apps(r), apps(before)
	for _, id := range slices.Sorted(keysOf(now)) {
		if was[id] == nil {
			out = append(out, r.name(id)+" is new.")
		}
	}
	gone := map[string]bool{}
	for _, id := range slices.Sorted(keysOf(was)) {
		if now[id] == nil {
			gone[before.name(id)] = true
			out = append(out, before.name(id)+" is gone.")
		}
	}
	list := func(kind, how string, names []string) {
		if n := len(names); n > 6 {
			names = append(names[:5:5], fmt.Sprintf("%d others", n-5))
		}
		if n := len(names); n > 1 {
			names = append(names[:n-2:n-2], names[n-2]+" and "+names[n-1])
		}
		if len(names) > 0 {
			out = append(out, kind+": "+how+" "+strings.Join(names, ", ")+".")
		}
	}
	for i := range privacyKinds {
		k := &privacyKinds[i]
		has := func(x *PrivacyReport) map[string]bool {
			m := map[string]bool{}
			for _, w := range x.row(k).Apps {
				if w.Level >= pvYou {
					m[w.App] = true
				}
			}
			return m
		}
		a, b := has(r), has(before)
		list(k.name, "now also", slices.DeleteFunc(slices.Sorted(keysOf(a)), func(n string) bool { return b[n] }))
		list(k.name, "no longer", slices.DeleteFunc(slices.Sorted(keysOf(b)), func(n string) bool { return a[n] || gone[n] }))
	}
	for i, j := range r.jobs() {
		if o := before.jobs()[i]; o.Now != j.Now {
			out = append(out, fmt.Sprintf("%s: %s, before that %s.", j.Name, j.Now, o.Now))
		}
	}
	if len(out) > 40 {
		out = append(out[:40], "…")
	}
	return out
}

func keysOf[V any](m map[string]V) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// ---------- keeping them ----------

type privacyPhone struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"` // the app's sign-in
	Reports []*PrivacyReport `json:"reports"`
}

// PhonePrivacy keeps the last reports of each phone.
type PhonePrivacy struct {
	h     *Hub
	path  string
	stock *PrivacyReport

	mu     sync.Mutex
	phones []*privacyPhone
}

func newPhonePrivacy(h *Hub, dir string) *PhonePrivacy {
	p := &PhonePrivacy{h: h, path: filepath.Join(dir, "phone-privacy.json"), stock: &PrivacyReport{}}
	if err := json.Unmarshal(stockAndroid, p.stock); err != nil {
		L.Errorf("privacy", "the measured Android can't be read: %v", err)
	}
	if b, err := os.ReadFile(p.path); err == nil {
		if err := json.Unmarshal(b, &p.phones); err != nil {
			L.Warnf("privacy", "the earlier reports can't be read: %v", err)
		}
	}
	return p
}

func (p *PhonePrivacy) Enabled() bool { return p != nil && p.h.serviceOn(phonePrivacy) }

// check says what's wrong with a report. It comes from a phone, so nothing in it is taken for granted.
func (r *PrivacyReport) check(now time.Time) error {
	if r.V != 1 {
		return errors.New("this RaidPilot is older than the app: update RaidPilot first")
	}
	if len(r.Apps) == 0 && r.Phone.OS != "grapheneos" || len(r.Apps) > 400 || r.Phone.Android == "" {
		return errors.New("the phone's answer isn't complete")
	}
	if at := time.UnixMilli(r.At); at.After(now.Add(time.Hour)) || at.Before(now.Add(-24*time.Hour)) {
		r.At = now.UnixMilli() // the phone's clock is off
	}
	cut := func(s *string) { *s = peerText(*s) }
	cut(&r.Phone.Maker)
	cut(&r.Phone.Model)
	cut(&r.Phone.Android)
	cut(&r.Phone.Patch)
	r.Apps = slices.DeleteFunc(r.Apps, func(a privacyApp) bool { return !googles(a.ID) || len(a.ID) > 120 })
	for i := range r.Apps {
		cut(&r.Apps[i].Name)
		cut(&r.Apps[i].Version)
	}
	return nil
}

func (p *PhonePrivacy) add(device string, r *PrivacyReport) (*privacyPhone, *PrivacyReport, error) {
	identity := device + "\n" + r.Phone.Maker + "\n" + r.Phone.Model
	if len(r.Install) == 32 {
		if _, err := hex.DecodeString(r.Install); err == nil {
			identity = "install:" + r.Install
			device += " · " + r.Install[:6]
		}
	}
	r.Install = "" // only persist the derived key and the short display suffix
	sum := sha256.Sum256([]byte(identity))
	id := hex.EncodeToString(sum[:6])
	p.mu.Lock()
	defer p.mu.Unlock()
	i := slices.IndexFunc(p.phones, func(x *privacyPhone) bool { return x.ID == id })
	if i < 0 {
		p.phones = append(p.phones, &privacyPhone{ID: id, Name: device})
		i = len(p.phones) - 1
	}
	x := p.phones[i]
	var before *PrivacyReport
	if n := len(x.Reports); n > 0 {
		before = x.Reports[n-1]
	}
	x.Reports = append(x.Reports, r)
	if n := len(x.Reports); n > privacyReports {
		x.Reports = slices.Clone(x.Reports[n-privacyReports:])
	}
	if len(p.phones) > privacyPhones { // the one that hasn't been heard from the longest goes
		at := func(x *privacyPhone) int64 { return x.Reports[len(x.Reports)-1].At }
		old := slices.MinFunc(p.phones, func(a, b *privacyPhone) int { return cmp.Compare(at(a), at(b)) })
		p.phones = slices.DeleteFunc(p.phones, func(y *privacyPhone) bool { return y == old })
	}
	return x, before, p.save()
}

func (p *PhonePrivacy) save() error {
	b, err := json.Marshal(p.phones)
	if err == nil {
		err = writeFileAtomic(p.path, b, 0o600)
	}
	return err
}

// view explains a phone's report of that time, or its latest.
func (p *PhonePrivacy) view(id string, at int64) *privacyView {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range p.phones {
		if x.ID != id && id != "" || len(x.Reports) == 0 {
			continue
		}
		i := len(x.Reports) - 1
		if at != 0 {
			if i = slices.IndexFunc(x.Reports, func(r *PrivacyReport) bool { return r.At == at }); i < 0 {
				return nil
			}
		}
		var before *PrivacyReport
		if i > 0 {
			before = x.Reports[i-1]
		}
		v := explain(x.Reports[i], before, p.stock)
		v.ID, v.Name = x.ID, x.Name
		for j := len(x.Reports) - 1; j >= 0; j-- {
			v.Times = append(v.Times, x.Reports[j].At)
		}
		return v
	}
	return nil
}

var errPrivacyOff = errors.New("Phone privacy is switched off (Settings → Services)")

func (p *PhonePrivacy) routes(mux *http.ServeMux) {
	api := func(fn func(w http.ResponseWriter, r *http.Request, s *Session)) http.HandlerFunc {
		return p.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if !p.Enabled() {
				jsonErr(w, http.StatusNotFound, errPrivacyOff)
				return
			}
			fn(w, r, s)
		})
	}
	mux.HandleFunc("GET /api/phoneprivacy", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		type phone struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			At   int64  `json:"at"`
		}
		list := []phone{}
		p.mu.Lock()
		for _, x := range p.phones {
			if n := len(x.Reports); n > 0 {
				list = append(list, phone{x.ID, x.Name, x.Reports[n-1].At})
			}
		}
		p.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"phones": list, "report": p.view("", 0)})
	}))
	mux.HandleFunc("GET /api/phoneprivacy/{id}", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var at int64
		_, _ = fmt.Sscan(r.URL.Query().Get("at"), &at)
		v := p.view(r.PathValue("id"), at)
		if v == nil {
			jsonErr(w, http.StatusNotFound, errors.New("there's no such report"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"report": v})
	}))
	mux.HandleFunc("DELETE /api/phoneprivacy/{id}", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		p.mu.Lock()
		p.phones = slices.DeleteFunc(p.phones, func(x *privacyPhone) bool { return x.ID == r.PathValue("id") })
		err := p.save()
		p.mu.Unlock()
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, err)
			return
		}
		L.Infof("privacy", "%s deleted a phone's reports", who(s))
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	}))
	// From the app on the phone. It gets the short version back, and nothing of earlier reports.
	mux.HandleFunc("POST /api/phoneprivacy", api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		in := &PrivacyReport{}
		b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
		if err == nil {
			err = json.Unmarshal(b, in)
		}
		if err == nil {
			err = in.check(time.Now())
		}
		if err != nil {
			jsonErr(w, http.StatusBadRequest, err)
			return
		}
		device := cmp.Or(s.Device, "Phone")
		if s.App && in.Install == "" {
			device += " · " + s.ID[:min(5, len(s.ID))]
		}
		x, before, err := p.add(device, in)
		if err != nil {
			jsonErr(w, http.StatusInternalServerError, err)
			return
		}
		v := explain(in, before, p.stock)
		fixed, given := 0, 0
		for _, row := range v.Rows {
			if row.Level == pvFixed {
				fixed++
			} else if row.Level >= pvYou {
				given++
			}
		}
		L.Infof("privacy", "privacy check of %s: %d apps of Google's", x.Name, v.Apps)
		writeJSON(w, http.StatusOK, map[string]any{"id": x.ID, "apps": v.Apps, "kinds": len(v.Rows), "fixed": fixed, "given": given, "sent": v.Sent, "sentAlone": v.SentAlone, "changes": len(v.Changes), "again": before != nil})
	}))
}
