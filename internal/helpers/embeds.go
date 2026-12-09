package helpers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/bwmarrin/discordgo"
	"github.com/flantig/AniDay2/internal/models"
	"github.com/flantig/AniDay2/internal/store"
)

const embedAccentColor = 0x5865F2

type EntryPayload struct {
	Embed      *discordgo.MessageEmbed
	Components []discordgo.MessageComponent
	File       *discordgo.File
}

// BuildEntryPayload renders an AniDay entry into a Discord embed, optional local
// attachment, and stateless action row shared by commands, buttons, and scheduler.
// Omits empty Synopsis fields on GAME/OTHER entries while preserving curated text.
func BuildEntryPayload(
	ctx context.Context,
	blobs store.BlobStore,
	entry models.Entry,
	idx int,
	total int,
	expanded bool,
) (EntryPayload, error) {
	title := strings.TrimSpace(entry.Title)
	if title == "" {
		title = "Unknown"
	}

	footerText := fmt.Sprintf("Page %d/%d", idx+1, total)
	if typeLabel := formatMediaTypeLabel(entry.MediaType); typeLabel != "" {
		footerText += " | " + typeLabel
	}
	if entry.IsNSFW {
		footerText += " | NSFW"
	}

	embed := &discordgo.MessageEmbed{
		Title:       FormatDayLabel(entry.DayKey),
		Description: fmt.Sprintf("**%s**", title),
		Color:       embedAccentColor,
		Footer: &discordgo.MessageEmbedFooter{
			Text: footerText,
		},
	}

	file, err := attachImage(ctx, blobs, entry.StorageKey, embed)
	if err != nil {
		return EntryPayload{}, err
	}

	if expanded {
		if !isNonAniListType(entry.MediaType) || strings.TrimSpace(entry.Description) != "" {
			embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
				Name:  "Synopsis",
				Value: formatSynopsis(entry.Description),
			})
		}
		embed.Fields = append(embed.Fields, &discordgo.MessageEmbedField{
			Name:  "Info",
			Value: formatInfo(entry),
		})
	}

	return EntryPayload{
		Embed: embed,
		Components: []discordgo.MessageComponent{
			BuildActionRow(entry.DayKey, idx, total, expanded),
		},
		File: file,
	}, nil
}

// attachImage populates embed.Image from blobs by calling TryPublicURL first.
// When public URL mode fails (including store.ErrR2QuotaExceeded), it fails
// closed on R2 spend by falling back to blobs.Read and attachment://<basename>;
// if local fallback also fails, both causes are wrapped in the returned error.
func attachImage(
	ctx context.Context,
	blobs store.BlobStore,
	storageKey string,
	embed *discordgo.MessageEmbed,
) (*discordgo.File, error) {
	if blobs == nil || strings.TrimSpace(storageKey) == "" {
		return nil, nil
	}

	publicURL, r2Err := blobs.TryPublicURL(ctx, storageKey)
	if r2Err == nil && publicURL != "" {
		embed.Image = &discordgo.MessageEmbedImage{URL: publicURL}
		return nil, nil
	}

	if r2Err == nil && blobs.UsesPublicURL() {
		return nil, nil
	}

	data, readErr := blobs.Read(ctx, storageKey)
	if readErr != nil {
		if errors.Is(r2Err, store.ErrR2QuotaExceeded) {
			return nil, fmt.Errorf(
				"r2 read quota exceeded and local fallback unavailable: %w (%w)",
				readErr,
				r2Err,
			)
		}
		if r2Err != nil {
			return nil, fmt.Errorf(
				"r2 public url unavailable (%w) and local fallback failed: %w",
				r2Err,
				readErr,
			)
		}
		return nil, readErr
	}

	filename := path.Base(strings.ReplaceAll(storageKey, "\\", "/"))
	embed.Image = &discordgo.MessageEmbedImage{URL: "attachment://" + filename}

	return &discordgo.File{
		Name:   filename,
		Reader: bytes.NewReader(data),
	}, nil
}
