package helpers

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/bwmarrin/discordgo"
)

const (
	reviewButtonPrefix = "sub"

	ReviewActionApprove  = "approve"
	ReviewActionEdit     = "edit"
	ReviewActionSynopsis = "synopsis"
	ReviewActionReject   = "reject"
)

type ReviewButtonState struct {
	Action       string
	SubmissionID int64
}

// BuildReviewRow builds the 4 moderation buttons (Approve, Edit Details,
// Edit Synopsis, Reject) encoded as sub:<action>:<id>. Pass disabled=true
// after a submission is approved or rejected so buttons lock in place.
func BuildReviewRow(id int64, disabled bool) discordgo.ActionsRow {
	approve := buttonSpec{
		label:    "Approve",
		style:    discordgo.SuccessButton,
		customID: encodeReviewButtonID(ReviewActionApprove, id),
		disabled: disabled,
	}

	edit := buttonSpec{
		label:    "Edit Details",
		style:    discordgo.PrimaryButton,
		customID: encodeReviewButtonID(ReviewActionEdit, id),
		disabled: disabled,
	}

	synopsis := buttonSpec{
		label:    "Edit Synopsis",
		style:    discordgo.SecondaryButton,
		customID: encodeReviewButtonID(ReviewActionSynopsis, id),
		disabled: disabled,
	}

	reject := buttonSpec{
		label:    "Reject",
		style:    discordgo.DangerButton,
		customID: encodeReviewButtonID(ReviewActionReject, id),
		disabled: disabled,
	}

	return discordgo.ActionsRow{
		Components: []discordgo.MessageComponent{
			makeButton(approve),
			makeButton(edit),
			makeButton(synopsis),
			makeButton(reject),
		},
	}
}

// ParseReviewButtonID decodes a custom ID formatted as sub:<action>:<id>.
// Rejects unknown prefixes, unsupported actions, and non-positive submission IDs.
func ParseReviewButtonID(customID string) (ReviewButtonState, bool) {
	parts := strings.Split(customID, ":")
	if len(parts) != 3 || parts[0] != reviewButtonPrefix {
		return ReviewButtonState{}, false
	}

	action := parts[1]
	switch action {
	case ReviewActionApprove, ReviewActionEdit, ReviewActionSynopsis, ReviewActionReject:
	default:
		return ReviewButtonState{}, false
	}

	id, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || id <= 0 {
		return ReviewButtonState{}, false
	}

	return ReviewButtonState{
		Action:       action,
		SubmissionID: id,
	}, true
}

func encodeReviewButtonID(action string, id int64) string {
	return fmt.Sprintf("%s:%s:%d", reviewButtonPrefix, action, id)
}
