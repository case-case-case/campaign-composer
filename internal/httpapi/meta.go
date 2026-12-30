package httpapi

import (
	"net/http"

	"campaigncomposer/internal/content"
	"campaigncomposer/internal/segment"
)

// meta tells the web app what it can't know by itself.
func (a *api) meta(w http.ResponseWriter, _ *http.Request) error {
	return writeJSON(w, http.StatusOK, map[string]any{
		"llm":    a.LLM.Name(),
		"cities": segment.Cities,
		"limits": map[string]int{
			"brief": content.MaxBrief, "sms": content.MaxSMSBody,
			"subject": content.MaxEmailSubject, "email_body": content.MaxEmailBody,
		},
	})
}
