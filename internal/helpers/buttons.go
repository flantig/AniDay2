package helpers

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/bwmarrin/discordgo"
)

const (
	buttonPrefix = "aniday"

	ActionToggle = "t"
	ActionPrev   = "p"
	ActionNext   = "n"
)

type ButtonState struct {
	Action   string
	DayKey   string
	Index    int
	Expanded bool
}

type buttonSpec struct {
	label    string
	style    discordgo.ButtonStyle
	customID string
	disabled bool
}

// BuildActionRow constructs stateless pagination and detail-toggle buttons.
// Each button uses a distinct action code so custom IDs remain unique even on 1-entry days.
func BuildActionRow(dayKey string, idx, total int, expanded bool) discordgo.ActionsRow {
	toggleLabel := "More"
	if expanded {
		toggleLabel = "Less"
	}

	prevIdx := idx - 1
	if prevIdx < 0 {
		prevIdx = 0
	}

	nextIdx := idx + 1
	if total > 0 && nextIdx >= total {
		nextIdx = total - 1
	}

	toggle := buttonSpec{
		label:    toggleLabel,
		style:    discordgo.PrimaryButton,
		customID: encodeButtonID(ActionToggle, dayKey, idx, !expanded),
	}

	prev := buttonSpec{
		label:    "Back",
		style:    discordgo.PrimaryButton,
		customID: encodeButtonID(ActionPrev, dayKey, prevIdx, false),
		disabled: idx <= 0,
	}

	next := buttonSpec{
		label:    "Next",
		style:    discordgo.PrimaryButton,
		customID: encodeButtonID(ActionNext, dayKey, nextIdx, false),
		disabled: total <= 1 || idx >= total-1,
	}

	return discordgo.ActionsRow{
		Components: []discordgo.MessageComponent{
			makeButton(toggle),
			makeButton(prev),
			makeButton(next),
		},
	}
}

func ParseButtonID(customID string) (ButtonState, bool) {
	parts := strings.Split(customID, ":")
	if len(parts) != 5 || parts[0] != buttonPrefix {
		return ButtonState{}, false
	}

	action := parts[1]
	switch action {
	case ActionToggle, ActionPrev, ActionNext:
	default:
		return ButtonState{}, false
	}

	dayKey := parts[2]
	if !IsValidDayKey(dayKey) {
		return ButtonState{}, false
	}

	idx, err := strconv.Atoi(parts[3])
	if err != nil || idx < 0 {
		return ButtonState{}, false
	}

	var expanded bool
	switch parts[4] {
	case "1":
		expanded = true
	case "0":
		expanded = false
	default:
		return ButtonState{}, false
	}

	return ButtonState{
		Action:   action,
		DayKey:   dayKey,
		Index:    idx,
		Expanded: expanded,
	}, true
}

func makeButton(spec buttonSpec) discordgo.Button {
	return discordgo.Button{
		Label:    spec.label,
		Style:    spec.style,
		CustomID: spec.customID,
		Disabled: spec.disabled,
	}
}

func encodeButtonID(action, dayKey string, idx int, expanded bool) string {
	expFlag := 0
	if expanded {
		expFlag = 1
	}

	return fmt.Sprintf("%s:%s:%s:%d:%d", buttonPrefix, action, dayKey, idx, expFlag)
}
