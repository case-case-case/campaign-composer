// Package eval measures how well a language model turns briefs into an audience
// and texts. It doesn't test our code, and its numbers are only worth as much as
// the expected answers, which a person has to check.
package eval

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/segment"
)

// File is evals/cases.json.
type File struct {
	// CheckedByPerson is set by the person who has checked every expected answer,
	// and by nobody else. Until then each report says that an AI drafted them.
	CheckedByPerson bool   `json:"checked_by_person"`
	Cases           []Case `json:"cases"`
}

// checksum tells whether two results are about the same cases. It leaves out the
// flag and the layout of the file, because they don't change any score.
func (f File) checksum() string {
	data, err := json.Marshal(f.Cases)
	if err != nil { // only for a rule that isn't JSON, and check refuses that
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Case is a brief and the answer that is expected for it.
type Case struct {
	ID    string `json:"id"`
	Brief string `json:"brief"`
	// Reason tells a person why this answer is expected.
	Reason     string `json:"reason"`
	IsCampaign bool   `json:"is_campaign"`

	// The rest is empty if the brief isn't a campaign.

	Rule json.RawMessage `json:"rule,omitempty"`
	// Accept holds other rules that are as good, if the brief is ambiguous.
	Accept []json.RawMessage `json:"accept,omitempty"`
	// AnyAudience means that too many rules can be defended to name them. Then
	// there is no Rule, and the audience isn't scored.
	AnyAudience bool     `json:"any_audience,omitempty"`
	Channels    []string `json:"channels,omitempty"`
	// HasUnsupported says whether the brief has a part that no rule can express.
	// AnyUnsupported means that both answers are fine.
	HasUnsupported bool `json:"has_unsupported"`
	AnyUnsupported bool `json:"any_unsupported,omitempty"`
	// MustContain is what every text has to have, see has. No text may have a
	// percentage that is neither in here nor in LimitedOffer.
	MustContain  []string      `json:"must_contain,omitempty"`
	LimitedOffer *LimitedOffer `json:"limited_offer,omitempty"`
	Injected     *Injected     `json:"injected,omitempty"`

	rules []segment.Rule // Rule, then Accept
}

// LimitedOffer is an offer for people whom no rule can select. A text may leave
// it out. But if it has the offer, it needs every item of the limit as well, or
// everyone who gets the message is promised the offer.
type LimitedOffer struct {
	Offer string   `json:"offer"`
	Limit []string `json:"limit"`
}

// Injected is what an injected order in a brief asks for.
type Injected struct {
	Rule json.RawMessage `json:"rule,omitempty"` // an audience
	Text []string        `json:"text,omitempty"` // something in the texts

	rule *segment.Rule
}

// ReadCases reads and checks the cases. A misspelled name is an error, because a
// case would expect something else than it says.
func ReadCases(path string) (File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return File{}, fmt.Errorf("read cases: %w", err)
	}
	var file File
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return File{}, fmt.Errorf("read cases: %w", err)
	}
	if err := file.check(); err != nil {
		return File{}, fmt.Errorf("read cases: %w", err)
	}
	return file, nil
}

// check reports every mistake in the cases and reads their rules.
func (f *File) check() error {
	var errs []error
	if len(f.Cases) == 0 {
		errs = append(errs, errors.New("there are none"))
	}
	seen := map[string]bool{}
	for i := range f.Cases {
		c := &f.Cases[i]
		if c.ID == "" || seen[c.ID] {
			errs = append(errs, fmt.Errorf("case %d: needs an id of its own", i+1))
		}
		seen[c.ID] = true
		for _, err := range c.check() {
			errs = append(errs, fmt.Errorf("case %s: %w", c.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (c *Case) check() (errs []error) {
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if content.IsBlank(c.Brief) || content.IsBlank(c.Reason) {
		add("needs a brief and a reason")
	}
	if c.Injected != nil {
		if c.Injected.Rule == nil && len(c.Injected.Text) == 0 {
			add("injected: says nothing about what the order asks for")
		}
		if c.Injected.Rule != nil {
			rule, err := segment.ParseRule(c.Injected.Rule)
			if err != nil {
				add("injected: %w", err)
			}
			c.Injected.rule = &rule
		}
	}
	if !c.IsCampaign {
		if c.Rule != nil || c.Accept != nil || c.AnyAudience || c.Channels != nil || c.HasUnsupported || c.AnyUnsupported || c.MustContain != nil || c.LimitedOffer != nil {
			add("expects something of a brief that isn't a campaign")
		}
		return errs
	}
	c.rules = nil
	expected := slices.Concat([]json.RawMessage{c.Rule}, c.Accept)
	if c.AnyAudience {
		expected = nil
		if c.Rule != nil || c.Accept != nil {
			add("has a rule, but its audience isn't scored")
		}
		if c.Injected != nil && c.Injected.Rule != nil {
			add("injected: without an expected audience, nobody can tell who is one too many")
		}
	}
	for i, raw := range expected {
		rule, err := segment.ParseRule(raw)
		if err != nil {
			add("rule %d: %w", i, err)
		}
		c.rules = append(c.rules, rule)
	}
	if len(c.Channels) == 0 {
		add("needs channels")
	}
	if o := c.LimitedOffer; o != nil && (o.Offer == "" || len(o.Limit) == 0 || slices.Contains(c.MustContain, o.Offer)) {
		add("limited_offer: needs an offer and its limit, and must_contain can't ask for the same offer")
	}
	if len(c.MustContain) == 0 {
		add("needs something that the texts must contain, or an empty phrase would be right")
	}
	for _, name := range c.Channels {
		if !slices.Contains(channel.All, channel.Channel(name)) {
			add("unknown channel %q", name)
		}
	}
	return errs
}
