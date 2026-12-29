package mockprovider

import "testing"

func TestLogKeepsNewest(t *testing.T) {
	s := New(Config{})
	for i := range maxEntries + 5 {
		s.record(Entry{Status: i})
	}
	log := s.Log()
	if len(log) != maxEntries || log[0].Status != 5 || log[len(log)-1].Status != maxEntries+4 {
		t.Errorf("%d entries, from %d to %d", len(log), log[0].Status, log[len(log)-1].Status)
	}
}
