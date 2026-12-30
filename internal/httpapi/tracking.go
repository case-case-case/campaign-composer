package httpapi

import (
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"campaigncomposer/internal/campaign"
	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/strictjson"
	"campaigncomposer/internal/tracking"
)

// events streams the totals of a campaign until it is completed.
func (a *api) events(w http.ResponseWriter, r *http.Request) error {
	c, err := a.campaigns.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	if c.Status != campaign.StatusApproved {
		return &apiError{status: http.StatusConflict, Code: "not_approved",
			Message: "Kampanya henüz onaylanmadı. Gönderim onaydan sonra izlenebilir."}
	}
	if r.Method == http.MethodHead {
		// There is no body that could end it, so it would run on unseen.
		writeStreamHeader(w)
		return nil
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

// listMessages returns a page of the recipient list. An empty filter means all,
// so a filter that can't be read is an error: without it the list would look
// complete.
func (a *api) listMessages(w http.ResponseWriter, r *http.Request) error {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return badInput(content.Problem{Code: "invalid", Message: "Adresteki filtreler okunamadı."})
	}
	var problems []content.Problem
	refuse := func(field string) {
		problems = append(problems, content.Problem{Field: field, Code: "invalid", Message: "Bu filtrenin değeri geçersiz."})
	}
	for _, name := range slices.Sorted(maps.Keys(query)) {
		switch {
		case !slices.Contains([]string{"state", "channel", "page"}, name):
			return badInput(content.Problem{Code: "unknown", Message: strictjson.Quote(name) + " diye bir filtre yok."})
		case len(query[name]) > 1:
			refuse(name)
		}
	}
	if len(problems) > 0 {
		return badInput(problems...)
	}
	f := tracking.Filter{State: query.Get("state"), Channel: channel.Channel(query.Get("channel")), Page: 1}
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
