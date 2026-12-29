package campaign

import (
	"github.com/jackc/pgx/v5/pgtype"

	"campaigncomposer/internal/audience"
	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
)

// Messages gives the last guard text that validation would already refuse.
func Messages(d content.Draft, ch channel.Channel, people []audience.Person) ([][]any, error) {
	return messages(pgtype.UUID{}, d, ch, people)
}
