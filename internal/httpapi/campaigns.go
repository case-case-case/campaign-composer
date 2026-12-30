package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"campaigncomposer/internal/campaign"
	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/segment"
)

// campaignAnswer is what every read and every successful write returns, so that
// the web app always shows a campaign together with the review of that version.
type campaignAnswer struct {
	Approval *campaign.Approval `json:"approval,omitempty"` // only from an approval
	Campaign campaign.Campaign  `json:"campaign"`
	Review   campaign.Review    `json:"review"`
}

func (a *api) writeCampaign(w http.ResponseWriter, r *http.Request, status int, c campaign.Campaign, approval *campaign.Approval) error {
	review, err := a.campaigns.Review(r.Context(), c)
	if err != nil {
		return err
	}
	return writeJSON(w, status, campaignAnswer{approval, c, review})
}

func (a *api) createCampaign(w http.ResponseWriter, r *http.Request) error {
	in, err := readBody(w, r)
	if err != nil {
		return err
	}
	brief := required[string](in, "brief")
	if err := in.err(); err != nil {
		return err
	}
	c, err := a.campaigns.Create(r.Context(), brief)
	if err != nil {
		return err
	}
	return a.writeCampaign(w, r, http.StatusCreated, c, nil)
}

// listItem leaves out what the list doesn't load. An empty rule or text would
// look as if the campaign had none.
type listItem struct {
	ID         string            `json:"id"`
	Brief      string            `json:"brief"`
	Channels   []channel.Channel `json:"channels"`
	Revision   int               `json:"revision"`
	Status     string            `json:"status"`
	CreatedAt  time.Time         `json:"created_at"`
	ApprovedAt *time.Time        `json:"approved_at"`
}

func (a *api) listCampaigns(w http.ResponseWriter, r *http.Request) error {
	list, err := a.campaigns.List(r.Context())
	if err != nil {
		return err
	}
	items := make([]listItem, len(list))
	for i, c := range list {
		items[i] = listItem{c.ID, c.Brief, c.Channels, c.Revision, c.Status, c.CreatedAt, c.ApprovedAt}
	}
	return writeJSON(w, http.StatusOK, map[string]any{"campaigns": items})
}

func (a *api) getCampaign(w http.ResponseWriter, r *http.Request) error {
	c, err := a.campaigns.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return a.writeCampaign(w, r, http.StatusOK, c, nil)
}

func (a *api) updateCampaign(w http.ResponseWriter, r *http.Request) error {
	in, err := readBody(w, r)
	if err != nil {
		return err
	}
	revision := required[int](in, "revision")
	edit := campaign.Edit{
		Brief:        optional[string](in, "brief"),
		Channels:     optional[[]channel.Channel](in, "channels"),
		SMSBody:      optional[string](in, "sms_body"),
		EmailSubject: optional[string](in, "email_subject"),
		EmailBody:    optional[string](in, "email_body"),
	}
	if raw := optional[json.RawMessage](in, "rule"); raw != nil {
		rule, err := segment.ParseRule(*raw)
		if err != nil {
			// The same problem as campaign reports for a rule that it can read.
			in.refuse("audience", "invalid_rule", "Hedef kitle koşulları geçersiz. Koşulları kontrol edin.")
		}
		edit.Rule = &rule
	}
	if edit == (campaign.Edit{}) && len(in.problems) == 0 {
		// Saving it would raise the revision, and be a conflict for others.
		in.refuse("", "no_change", "Kaydedilecek bir değişiklik yok.")
	}
	if err := in.err(); err != nil {
		return err
	}
	c, err := a.campaigns.Update(r.Context(), r.PathValue("id"), revision, edit)
	if err != nil {
		return err
	}
	return a.writeCampaign(w, r, http.StatusOK, c, nil)
}

func (a *api) approveCampaign(w http.ResponseWriter, r *http.Request) error {
	in, err := readBody(w, r)
	if err != nil {
		return err
	}
	revision := required[int](in, "revision")
	var confirmed []string
	if list := optional[[]string](in, "confirmed"); list != nil {
		confirmed = *list
	}
	if err := in.err(); err != nil {
		return err
	}
	id := r.PathValue("id")
	approval, err := a.campaigns.Approve(r.Context(), id, revision, confirmed)
	if invalid, ok := errors.AsType[*campaign.InvalidError](err); ok {
		return &apiError{status: http.StatusUnprocessableEntity, Code: "invalid",
			Message:  "Kampanya bu haliyle onaylanamaz. Sorunları düzeltin ve istenen onayları verin.",
			Problems: invalid.Problems, MissingConfirmations: invalid.MissingConfirmations}
	}
	if err != nil {
		return err
	}
	// Nothing about the campaign changes any more, so a second click reads the same.
	c, err := a.campaigns.Get(r.Context(), id)
	if err != nil {
		return err
	}
	return a.writeCampaign(w, r, http.StatusOK, c, &approval)
}
