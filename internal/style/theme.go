// Package style owns the visual roles used by Hookline's workspace.
package style

import (
	"fmt"
	"sort"

	"github.com/charmbracelet/lipgloss"
)

// Theme is a named palette of semantic terminal colours.
type Theme struct {
	ID, Name                     string
	Base, Dim, Faint             lipgloss.TerminalColor
	Accent, Accent2              lipgloss.TerminalColor
	Good, Warn, Bad              lipgloss.TerminalColor
	Border, BorderFocus, Title   lipgloss.TerminalColor
	Canvas, Surface, SurfaceLive lipgloss.TerminalColor
	Methods                      MethodSet
	JSON                         JSONSet
}

type MethodSet struct {
	Get, Post, Put, Patch, Delete, Other lipgloss.TerminalColor
}

type JSONSet struct {
	Key, Str, Num, Bool, Null, Punct, Brace lipgloss.TerminalColor
}

var registry = map[string]Theme{}

// Register adds a theme during package initialisation.
func Register(t Theme) { registry[t.ID] = t }

func Lookup(id string) (Theme, error) {
	t, ok := registry[id]
	if !ok {
		return Theme{}, fmt.Errorf("style: unknown theme %q", id)
	}
	return t, nil
}

func IDs() []string {
	ids := make([]string, 0, len(registry))
	for id := range registry {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Detect uses the renderer's background detection for Auto and forces
// explicit Dark, Light, or Mono choices independently of the terminal.
func Detect(prefers string) (Theme, error) {
	if prefers == "" || prefers == "auto" {
		return workspacePalette("auto", "Auto"), nil
	}
	return Lookup(prefers)
}

func workspacePalette(id, name string) Theme {
	color := func(dark, light string) lipgloss.TerminalColor {
		switch id {
		case "dark":
			return lipgloss.Color(dark)
		case "light":
			return lipgloss.Color(light)
		case "mono":
			return lipgloss.NoColor{}
		default:
			return lipgloss.AdaptiveColor{Dark: dark, Light: light}
		}
	}

	base := color("#F2F3FF", "#1C2033")
	dim := color("#A6AEC8", "#505871")
	accent := color("#BB9AFF", "#5B30C9")
	info := color("#62DAFF", "#005C80")
	good := color("#61E8AE", "#006B46")
	warn := color("#FFD166", "#825000")
	bad := color("#FFA4B6", "#A81C49")
	active := color("#282049", "#EEE8FF")
	return Theme{
		ID: id, Name: name,
		Base: base, Dim: dim, Faint: dim,
		Accent: accent, Accent2: good,
		Good: good, Warn: warn, Bad: bad,
		Border: color("#65718D", "#747F97"), BorderFocus: accent, Title: base,
		Canvas: color("#141725", "#F4F4FA"), Surface: active, SurfaceLive: active,
		Methods: MethodSet{Get: info, Post: good, Put: warn, Patch: accent, Delete: bad, Other: dim},
		JSON:    JSONSet{Key: accent, Str: good, Num: warn, Bool: info, Null: bad, Punct: dim, Brace: dim},
	}
}

func init() {
	Register(workspacePalette("dark", "Dusk"))
	Register(workspacePalette("light", "Linen"))
	Register(workspacePalette("mono", "Graphite"))
}
