package httpapi

import (
	"log/slog"
	"net/http"

	"campaigncomposer/internal/generate"
)

// generate streams the progress of a generation. The part and the campaign are
// checked first, because after the first byte everything has to be an event.
func (a *api) generate(w http.ResponseWriter, r *http.Request) error {
	in, err := readBody(w, r)
	if err != nil {
		return err
	}
	revision, part := required[int](in, "revision"), required[string](in, "part")
	if len(in.problems) == 0 && part != generate.All && part != generate.Messages {
		in.refuse("part", "invalid", `Bu alan "all" ya da "messages" olmalı.`)
	}
	if err := in.err(); err != nil {
		return err
	}
	id := r.PathValue("id")
	if _, err := a.campaigns.Get(r.Context(), id); err != nil {
		return err
	}

	s := a.openStream(w, r)
	defer s.close()
	err = a.generator.Run(s.ctx, id, revision, part, func(e generate.Event) error { return s.send(e.Name, e.Data) })
	// The browser has got an error event. If it has left, nothing of ours broke.
	if err != nil && s.ctx.Err() == nil {
		slog.ErrorContext(s.ctx, "generation failed", "campaign", id, "error", err)
	}
	return nil
}
