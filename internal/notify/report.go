package notify

import (
	"fmt"
	"strings"
	"time"
)

// Update is one available mod update.
type Update struct {
	Mod       string `json:"mod"`
	ProjectID string `json:"projectId,omitempty"`
	Current   string `json:"current"`
	Available string `json:"available"`
}

// Report is what a check found, in the form every output channel shares.
type Report struct {
	Instance  string    `json:"instance"`
	MCVersion string    `json:"mcVersion,omitempty"`
	Loader    string    `json:"loader,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
	// Updates is the full set of updates available now.
	Updates []Update `json:"updates"`
	// New is the subset of Updates that the previous check did not report.
	New []Update `json:"new"`
}

// maxListed is how many mods a notification names before summarising the rest;
// a desktop toast has room for a handful of lines at most.
const maxListed = 5

// Title is the one-line headline shared by every channel.
func (r Report) Title() string {
	n := len(r.Updates)
	noun := "updates"
	if n == 1 {
		noun = "update"
	}
	return fmt.Sprintf("%d mod %s available for %s", n, noun, r.Instance)
}

// Lines lists the updates as "Mod current → available", newest-to-the-user
// first, capped at maxListed with a "+N more" tail.
func (r Report) Lines() []string {
	isNew := map[string]bool{}
	for _, u := range r.New {
		isNew[u.key()] = true
	}
	ordered := make([]Update, 0, len(r.Updates))
	for _, u := range r.Updates {
		if isNew[u.key()] {
			ordered = append(ordered, u)
		}
	}
	for _, u := range r.Updates {
		if !isNew[u.key()] {
			ordered = append(ordered, u)
		}
	}

	var lines []string
	for i, u := range ordered {
		if i == maxListed {
			lines = append(lines, fmt.Sprintf("+%d more", len(ordered)-maxListed))
			break
		}
		lines = append(lines, fmt.Sprintf("%s %s → %s", u.Mod, u.Current, u.Available))
	}
	return lines
}

// Hint is the command that acts on the report.
func (r Report) Hint() string { return "modharbor update " + r.Instance }

// Message renders the report as a desktop notification.
func (r Report) Message() Message {
	return Message{Title: r.Title(), Body: strings.Join(r.Lines(), "\n")}
}

// Text renders the report as plain text for chat-style webhooks.
func (r Report) Text() string {
	var b strings.Builder
	b.WriteString(r.Title())
	for _, l := range r.Lines() {
		b.WriteString("\n• ")
		b.WriteString(l)
	}
	b.WriteString("\nRun `" + r.Hint() + "` to install.")
	return b.String()
}

func (u Update) key() string {
	return u.ProjectID + "\x00" + u.Mod + "\x00" + u.Available
}
