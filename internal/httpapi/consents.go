package httpapi

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"campaigncomposer/internal/channel"
)

// putConsent grants or withdraws the consent of one person for one channel. The
// workers look at it again before every attempt.
func (a *api) putConsent(w http.ResponseWriter, r *http.Request) error {
	in, err := readBody(w, r)
	if err != nil {
		return err
	}
	granted := required[bool](in, "granted")
	if err := in.err(); err != nil {
		return err
	}
	unknown := notFound("Kullanıcı ya da kanal bulunamadı.")
	id, ch := r.PathValue("id"), channel.Channel(r.PathValue("channel"))
	user, err := strconv.ParseInt(id, 10, 64)
	// An ID counts only as we write it, so not "+1" or "01".
	if err != nil || strconv.FormatInt(user, 10) != id || !slices.Contains(channel.All, ch) {
		return unknown
	}
	// A person without a row has never agreed, and can do so now.
	tag, err := a.Pool.Exec(r.Context(), `INSERT INTO consents (user_id, channel, granted)
		SELECT id, $2, $3 FROM users WHERE id = $1
		ON CONFLICT (user_id, channel) DO UPDATE SET granted = EXCLUDED.granted, updated_at = now()`, user, ch, granted)
	if err != nil {
		return fmt.Errorf("save consent: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return unknown
	}
	return writeJSON(w, http.StatusOK, map[string]bool{"granted": granted})
}
