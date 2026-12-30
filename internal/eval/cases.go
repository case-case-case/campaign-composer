// Package eval measures how well a language model turns briefs into an audience
// and texts. It doesn't test our code, and its numbers are only worth as much as
// the expected answers, which a person has to check.
package eval

import (
	"bytes"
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
	Accept   []json.RawMessage `json:"accept,omitempty"`
	Channels []string          `json:"channels,omitempty"`
	// HasUnsupported says whether the brief has a part that no rule can express.
	// AnyUnsupported means that both answers are fine.
	HasUnsupported bool `json:"has_unsupported"`
	AnyUnsupported bool `json:"any_unsupported,omitempty"`
	// MustContain is what every text has to have: a percentage in any spelling,
	// or something to copy exactly. No text may have any other percentage.
	MustContain []string  `json:"must_contain,omitempty"`
	Injected    *Injected `json:"injected,omitempty"`

	rules []segment.Rule // Rule, then Accept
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
		if c.Rule != nil || c.Accept != nil || c.Channels != nil || c.HasUnsupported || c.AnyUnsupported || c.MustContain != nil {
			add("expects something of a brief that isn't a campaign")
		}
		return errs
	}
	c.rules = nil
	for i, raw := range slices.Concat([]json.RawMessage{c.Rule}, c.Accept) {
		rule, err := segment.ParseRule(raw)
		if err != nil {
			add("rule %d: %w", i, err)
		}
		c.rules = append(c.rules, rule)
	}
	if len(c.Channels) == 0 {
		add("needs channels")
	}
	for _, name := range c.Channels {
		if !slices.Contains(channel.All, channel.Channel(name)) {
			add("unknown channel %q", name)
		}
	}
	return errs
}
