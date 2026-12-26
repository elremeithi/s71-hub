package main

// What the assistant can work with beyond the hub itself. Each service is one aiLink: whether it's
// set up, what it needs, a few words for the model and its actions. To add a service, write its
// file (ai_arr.go is the example), and put its link in aiLinks: the settings page, the chat's
// suggestions, the instructions and the approval cards follow from it.
//
// The rules for every link:
//   - looking something up may run by itself; anything that changes something starts at "approve"
//   - Prepare works out exactly what will happen, from the service's own answers; the card shows
//     that, never the model's words. Lists go on the card as items the user can untick
//   - keep descriptions short: the model reads every action before the first answer, and on a
//     small server that takes time

import (
	"context"
	"encoding/json"
	"strings"
)

type aiLink struct {
	ID    string // also what an action's Need says
	Name  string // the group on the settings page
	Needs string // what's missing while it isn't set up, for the settings page
	On    func(h *Hub) bool
	Rules string                                                 // lines for the model's instructions, while it's on
	Quick func(ctx context.Context, h *Hub, msg string) *aiQuick // a message that needs no model to understand, or nil
	Ask   []string                                               // example messages on an empty chat
	Tools func(h *Hub) []*aiTool                                 // nil: its actions are among the hub's own (ai_tools.go)
}

// aiQuick is an action the hub is sure the user asked for, from their words alone.
type aiQuick struct {
	Tool  string
	Args  aiArgs
	Final bool // its result is the answer
}

// The order is the order on the settings page and in the model's instructions.
var aiLinks []*aiLink

func init() { // the links' actions refer back to this list
	aiLinks = []*aiLink{
		{ID: "unraid", Name: "Unraid", Needs: "UNRAID_URL and UNRAID_API_KEY in the container settings",
			On: func(h *Hub) bool { return h.guard.url != "" && h.guard.key != "" }},
		{ID: "arr", Name: "Movies and shows", Needs: "Radarr or Sonarr in ArrDeck, and ArrDeck switched on", On: arrOn,
			Rules: `- Movies and shows: use add_titles to add or download them, in one call for all of them. If the user pasted a list, leave titles out: the hub reads the list itself.`,
			Ask:   []string{"Add these movies: Dune (2021), Arrival, Blade Runner 2049", "What's downloading right now?"}, Tools: arrTools, Quick: arrQuick},
		{ID: "ha", Name: "Home Assistant", Needs: "HA_URL and HA_TOKEN in the container settings",
			On: func(*Hub) bool { return haOn() }, Ask: []string{"Which lights are on?"}},
		{ID: homenetApp, Name: "Home network", Needs: "Home network, under Settings, Services", On: func(h *Hub) bool { return h.homenet.Enabled() },
			Tools: homenetTools, Quick: homenetQuick, Ask: []string{"How is the internet?"}},
	}
}

func aiLinkOf(id string) *aiLink {
	for _, l := range aiLinks {
		if l.ID == id {
			return l
		}
	}
	return nil
}

// aiSystem is the model's instructions: the hub's own, and a few lines for each service that's
// set up. It stays the same from message to message, so the engine keeps it cached.
func (h *Hub) aiSystem() string {
	var b strings.Builder
	b.WriteString(aiRules)
	for _, l := range aiLinks {
		if l.Rules != "" && l.On(h) {
			b.WriteString("\n" + l.Rules)
		}
	}
	return b.String()
}

// ---- cards with a list ----

// aiItem is one line on an approval card: something the action would do, which the user can untick,
// or something it leaves alone and why.
type aiItem struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	Note  string     `json:"note,omitempty"`
	Image string     `json:"image,omitempty"`
	State string     `json:"state"`          // new | check (the user should look) | have | none
	On    bool       `json:"on"`             // ticked
	Pick  []aiChoice `json:"pick,omitempty"` // when more than one thing fits: the first is chosen unless the user picks another
}

// aiOption is a setting on a card, such as the quality to download in.
type aiOption struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Value  string     `json:"value"`
	Values []aiChoice `json:"values"`
}

type aiChoice struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Title string `json:"title,omitempty"` // the item's name and picture when this one is picked
	Image string `json:"image,omitempty"`
}

// aiPicks is what the user left ticked and chose on a card.
type aiPicks struct {
	On      []string          // the ids of ticked items
	Pick    map[string]string // item id → choice id
	Options map[string]string // option id → value
}

// apply puts the user's choices on the card. Only what the hub itself offered can be chosen.
func (v *aiToolView) apply(p *aiPicks) {
	if p == nil {
		return
	}
	on := map[string]bool{}
	for _, id := range p.On {
		on[id] = true
	}
	for i := range v.Items {
		it := &v.Items[i]
		it.On = on[it.ID] && (it.State == "new" || it.State == "check")
		if c := p.Pick[it.ID]; c != "" {
			for j, x := range it.Pick {
				if x.ID == c {
					it.Pick[0], it.Pick[j] = it.Pick[j], it.Pick[0]
					it.Name, it.Image = cmpStr(x.Title, x.Name), x.Image
				}
			}
		}
	}
	for i := range v.Options {
		for _, x := range v.Options[i].Values {
			if x.ID == p.Options[v.Options[i].ID] {
				v.Options[i].Value = x.ID
			}
		}
	}
}

func (v *aiToolView) option(id string) string {
	for _, o := range v.Options {
		if o.ID == id {
			return o.Value
		}
	}
	return ""
}

// aiCard lets an action's Prepare and Run reach its card, and say how far they are.
type aiCard struct {
	*aiToolView
	Said   []string // the user's latest messages, the last one first
	Answer string   // set by Prepare when there's nothing to do: the reply to the user
	show   func()   // sends the card to the page again
}

func (c *aiCard) step(s string) {
	c.Step = s
	if c.show != nil {
		c.show()
	}
}

type aiCardKey struct{}

func aiCardOf(ctx context.Context) *aiCard {
	if c, ok := ctx.Value(aiCardKey{}).(*aiCard); ok {
		return c
	}
	return &aiCard{aiToolView: &aiToolView{}}
}

// keep stores what Prepare found for Run, through a restart of the hub too.
func (a aiArgs) keep(k string, v any) {
	b, _ := json.Marshal(v)
	a["_"+k] = string(b)
}

func (a aiArgs) kept(k string, v any) bool {
	s, _ := a["_"+k].(string)
	return s != "" && json.Unmarshal([]byte(s), v) == nil
}
