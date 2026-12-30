package httpapi

import (
	"net/http"
	"slices"
	"strconv"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/tracking"
)

// events streams the totals of a campaign until it is completed.
func (a *api) events(w http.ResponseWriter, r *http.Request) error {
	c, err := a.campaigns.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if c.Status != "approved" {
		return &apiError{status: http.StatusConflict, Code: "not_approved",
			Message: "Kampanya henüz onaylanmadı. Gönderim onaydan sonra izlenebilir."}
	}
	s := a.openStream(w, r)
	defer s.close()
	// Not the ID from the address: that one may have capital letters.
	for totals := range a.hub.Subscribe(s.ctx, c.ID) {
		if s.send("totals", totals) != nil {
			break // the browser has left
		}
	}
	return nil
}

// listMessages returns a page of the recipient list. An empty filter means all.
func (a *api) listMessages(w http.ResponseWriter, r *http.Request) error {
	query := r.URL.Query()
	f := tracking.Filter{State: query.Get("state"), Channel: channel.Channel(query.Get("channel")), Page: 1}
	var problems []content.Problem
	refuse := func(field string) {
		problems = append(problems, content.Problem{Field: field, Code: "invalid", Message: "Bu filtrenin değeri geçersiz."})
	}
	if f.State != "" && !slices.Contains(tracking.States, f.State) {
		refuse("state")
	}
	if f.Channel != "" && !slices.Contains(channel.All, f.Channel) {
		refuse("channel")
	}
	if page := query.Get("page"); page != "" {
		// 32 bits, so that the offset can't overflow.
		n, err := strconv.ParseInt(page, 10, 32)
		if err != nil || n < 1 {
			refuse("page")
		}
		f.Page = int(n)
	}
	if len(problems) > 0 {
		return badInput(problems...)
	}
	c, err := a.campaigns.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	page, err := tracking.ReadMessages(r.Context(), a.Pool, c.ID, f)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, page)
}
