package audience_test

import (
	"context"
	"testing"

	"campaigncomposer/internal/audience"
	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/content"
	"campaigncomposer/internal/segment"
)

func longest(t *testing.T, d database, r segment.Rule, ch channel.Channel, text string) content.Values {
	t.Helper()
	got, err := audience.Longest(context.Background(), d, r, now, ch, text)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestLongest(t *testing.T) {
	sms := map[channel.Channel]bool{channel.SMS: true}
	d := newDatabase(t,
		// Longest name, shortest city.
		user{name: "Abdurrahman", city: "Van", consents: sms},
		// Longest city, shortest name.
		user{name: "Ali", city: "Kahramanmaraş", consents: sms},
		// Longest together.
		user{name: "Muhammed", city: "Gaziantep", consents: sms},
		// As long as the one before, with a higher ID.
		user{name: "Mustafa1", city: "Balıkesir", consents: sms},
		// Longer than everyone, but may not be sent an SMS.
		user{name: "Abdurrahmangazi", city: "Afyonkarahisar",
			consents: map[channel.Channel]bool{channel.SMS: false, channel.Email: true}},
	)

	for _, tt := range []struct {
		name string
		ch   channel.Channel
		text string
		want content.Values
	}{
		{"both variables", channel.SMS, "{{first_name}} {{city}}", content.Values{FirstName: "Muhammed", City: "Gaziantep"}},
		{"name only", channel.SMS, "{{first_name}}", content.Values{FirstName: "Abdurrahman", City: "Van"}},
		{"city only", channel.SMS, "{{city}}", content.Values{FirstName: "Ali", City: "Kahramanmaraş"}},
		// The repeated variable counts each time.
		{"repeated variable", channel.SMS, "{{first_name}}{{city}}{{city}}{{city}}", content.Values{FirstName: "Ali", City: "Kahramanmaraş"}},
		{"consent for the channel", channel.Email, "{{first_name}}", content.Values{FirstName: "Abdurrahmangazi", City: "Afyonkarahisar"}},
		{"no variables", channel.SMS, "Merhaba {{isim}}", content.Values{}},
	} {
		if got := longest(t, d, rule(), tt.ch, tt.text); got != tt.want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}

	nobody := rule(segment.City{Op: "in", Values: []string{"Trabzon"}})
	if got := longest(t, d, nobody, channel.SMS, "{{first_name}}"); got != (content.Values{}) {
		t.Errorf("empty audience: got %+v", got)
	}

	if _, err := audience.Longest(context.Background(), d, rule(), now, "fax", "{{city}}"); err == nil {
		t.Error("unknown channel: no error")
	}
}

// The fallback name is longer than a short name, so a person without a name can
// be the longest.
func TestLongestFallback(t *testing.T) {
	sms := map[channel.Channel]bool{channel.SMS: true}
	d := newDatabase(t,
		user{name: "Abdurrahman", city: "Van", consents: sms},
		user{name: "", city: "Ağrı", consents: sms},
	)
	got := longest(t, d, rule(), channel.SMS, "{{first_name}}")
	if want := (content.Values{City: "Ağrı"}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// A name that holds a link is sent as the fallback, so its own length doesn't
// count.
func TestLongestNameWithLink(t *testing.T) {
	sms := map[channel.Channel]bool{channel.SMS: true}
	d := newDatabase(t,
		user{name: "evil.com/a-very-long-path-here", city: "Van", consents: sms},
		user{name: "Abdurrahman Abdurrahman", city: "Ağrı", consents: sms},
	)
	got := longest(t, d, rule(), channel.SMS, "{{first_name}}")
	if want := (content.Values{FirstName: "Abdurrahman Abdurrahman", City: "Ağrı"}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
