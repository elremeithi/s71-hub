package main

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"
)

type piholeService struct {
	Name    string   `json:"name"`
	Domains []string `json:"domains"`
}

// Keep the roots visible and editable. Don't include shared platforms such as
// googleapis.com or cloudfront.net just to allow one of their customers.
var piholeServices = []piholeService{
	{"ChatGPT", []string{"chatgpt.com", "auth.openai.com", "oaistatic.com", "oaiusercontent.com"}},
	{"Discord", []string{"discord.com", "discord.gg", "discordapp.com", "discordapp.net", "discord.media"}},
	{"Facebook and Messenger", []string{"facebook.com", "facebook.net", "fbcdn.net", "fbsbx.com", "messenger.com"}},
	{"Fortnite and Epic Games", []string{"fortnite.com", "epicgames.com", "epicgames.dev"}},
	{"Gmail", []string{"gmail.com", "mail.google.com", "gmail.googleapis.com"}},
	{"Google Play", []string{"play.google.com", "play.googleapis.com", "android.clients.google.com", "play-lh.googleusercontent.com"}},
	{"Instagram", []string{"instagram.com", "cdninstagram.com"}},
	{"Netflix", []string{"netflix.com", "netflix.net", "nflxext.com", "nflximg.net", "nflximg.com", "nflxso.net", "nflxvideo.net"}},
	{"Plex", []string{"plex.tv", "plex.direct", "plexapp.com"}},
	{"Reddit", []string{"reddit.com", "redd.it", "redditstatic.com", "redditmedia.com"}},
	{"Snapchat", []string{"snapchat.com", "sc-cdn.net"}},
	{"Spotify", []string{"spotify.com", "spotifycdn.com", "scdn.co", "spotify.net"}},
	{"Telegram", []string{"telegram.org", "t.me", "telegram.me"}},
	{"TikTok", []string{"tiktok.com", "tiktokv.com", "tiktokcdn.com", "tiktokcdn-us.com", "tiktokv.us"}},
	{"Twitch", []string{"twitch.tv", "ttvnw.net", "jtvnw.net", "twitchcdn.net"}},
	{"WhatsApp", []string{"whatsapp.com", "whatsapp.net", "wa.me"}},
	{"X (Twitter)", []string{"x.com", "twitter.com", "t.co", "twimg.com"}},
	{"YouTube", []string{"youtube.com", "youtu.be", "googlevideo.com", "ytimg.com", "youtube-nocookie.com", "youtube.googleapis.com", "youtubei.googleapis.com", "yt3.ggpht.com"}},
}

const serviceNote = "Service ·"
const serviceStart = `(^|\.)(`
const serviceEnd = `)$`

// One Pi-hole rule per service makes add/remove atomic and leaves any existing
// exact entries intact. Use only literal DNS names with a label boundary.
func (s piholeService) pattern() (string, error) {
	if strings.TrimSpace(s.Name) == "" || len([]rune(s.Name)) > 80 {
		return "", errors.New("give the service a name of up to 80 characters")
	}
	if len(s.Domains) == 0 || len(s.Domains) > 32 {
		return "", errors.New("give 1 to 32 domain names")
	}
	parts := make([]string, 0, len(s.Domains))
	for _, d := range s.Domains {
		d = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
		if _, err := publicsuffix.EffectiveTLDPlusOne(d); err != nil || len(d) > 253 || !domainRe.MatchString(d) || strings.ContainsAny(d, "*_") || net.ParseIP(d) != nil {
			return "", fmt.Errorf("give a domain like example.com instead of %q", d)
		}
		for label := range strings.SplitSeq(d, ".") {
			if len(label) > 63 {
				return "", fmt.Errorf("a label in %q is too long", d)
			}
		}
		parts = append(parts, regexp.QuoteMeta(d))
	}
	slices.Sort(parts)
	pattern := serviceStart + strings.Join(slices.Compact(parts), "|") + serviceEnd
	if len(pattern) > 512 {
		return "", errors.New("too many characters for one rule, try fewer domains")
	}
	return pattern, nil
}

// Recover the saved names from Pi-hole itself, even after a preset changes.
// Leave edited or unrelated patterns in the regular domain list.
func describePiholeServices(out map[string]any) {
	out["services"] = piholeServices
	prefix := ourComment(serviceNote) + " "
	rows, _ := out["domains"].([]any)
	for _, row := range rows {
		x, _ := row.(map[string]any)
		if x["type"] != "allow" || x["kind"] != "regex" {
			continue
		}
		comment, _ := x["comment"].(string)
		name, ok := strings.CutPrefix(comment, prefix)
		if !ok {
			continue
		}
		pattern, _ := x["domain"].(string)
		body := strings.TrimSuffix(strings.TrimPrefix(pattern, serviceStart), serviceEnd)
		svc := piholeService{name, strings.Split(strings.ReplaceAll(body, `\.`, "."), "|")}
		if want, err := svc.pattern(); err == nil && want == pattern {
			x["service"] = svc
		}
	}
}
