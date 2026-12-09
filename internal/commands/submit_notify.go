package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/helpers"
	"github.com/flantig/AniDay2/internal/models"
)

const notifyTimeout = 5 * time.Second

// notifySubmitter DMs the submitter the moderation outcome after a decision
// has been committed. It is best effort: it opens the DM channel and sends
// one message on its own 5 s context, never retries, and never changes the
// decision. A user who cannot be DMed (Discord 50007, e.g. no shared server
// or DMs closed) is skipped silently; other failures are only logged.
func (h *Handler) notifySubmitter(s *discordgo.Session, sub models.Submission, approved bool) {
	userID := strings.TrimSpace(sub.SubmitterID)
	if userID == "" {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()

	dm, err := s.UserChannelCreate(userID, discordgo.WithContext(ctx))
	if err == nil {
		_, err = s.ChannelMessageSend(dm.ID, submitterNotice(sub, approved), discordgo.WithContext(ctx))
	}
	if err != nil && !isCannotDMError(err) {
		h.logf("notify submitter sub=%d failed: %v", sub.ID, err)
	}
}

// submitterNotice is the AniDay-branded DM text for an approve or reject.
func submitterNotice(sub models.Submission, approved bool) string {
	day := helpers.FormatDayLabel(sub.DayKey)
	if approved {
		return fmt.Sprintf(
			"Your AniDay submission #%d for %s was approved and added to the archive. Thanks for contributing!",
			sub.ID,
			day,
		)
	}

	return fmt.Sprintf(
		"Your AniDay submission #%d for %s was not accepted this time. Thanks for contributing, and feel free to submit another image.",
		sub.ID,
		day,
	)
}

// isCannotDMError reports whether err is Discord's 50007 "Cannot send
// messages to this user" REST error.
func isCannotDMError(err error) bool {
	var restErr *discordgo.RESTError

	return errors.As(err, &restErr) &&
		restErr.Message != nil &&
		restErr.Message.Code == discordgo.ErrCodeCannotSendMessagesToThisUser
}
