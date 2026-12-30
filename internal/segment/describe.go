package segment

import (
	"fmt"
	"strconv"
	"strings"
)

func (c City) Describe() string {
	if c.Op == "not_in" {
		return "Şehir: " + list(c.Values, "ve") + " hariç"
	}
	return "Şehir: " + list(c.Values, "veya")
}

func (e Event) Describe() string {
	var did string
	switch {
	case e.Event == "cart_add" && e.Did:
		did = "sepete ürün ekledi"
	case e.Event == "cart_add":
		did = "sepete ürün eklemedi"
	case e.Did:
		did = "satın alma yaptı"
	default:
		did = "satın alma yapmadı"
	}
	return lastDays(e.WithinDays) + " " + did
}

func (a AbandonedCart) Describe() string {
	return lastDays(a.WithinDays) + " sepete ürün ekledi ve o zamandan beri satın almadı"
}

func (p PurchaseCount) Describe() string {
	if p.Op == "lte" && p.Value == 0 {
		return lastDays(p.WithinDays) + " hiç satın alma yapmadı"
	}
	return fmt.Sprintf("%s %s %d kez satın alma yaptı", lastDays(p.WithinDays), bound(p.Op), p.Value) + withNonBuyers(p.Op)
}

func (t TotalSpent) Describe() string {
	return fmt.Sprintf("%s %s %s TL harcadı", lastDays(t.WithinDays), bound(t.Op), Thousands(t.AmountTRY)) + withNonBuyers(t.Op)
}

func (s SignedUp) Describe() string {
	if s.Op == "before" {
		return fmt.Sprintf("%d günden daha uzun süre önce kaydoldu", s.Days)
	}
	return lastDays(s.Days) + " kaydoldu"
}

func lastDays(days int) string { return fmt.Sprintf("Son %d günde", days) }

func bound(op string) string {
	if op == "lte" {
		return "en fazla"
	}
	return "en az"
}

// withNonBuyers warns that "at most" also selects people who bought nothing,
// which the words for spending or buying don't suggest.
func withNonBuyers(op string) string {
	if op == "lte" {
		return " (hiç alışveriş yapmayanlar dahil)"
	}
	return ""
}

// list joins names as Turkish does: "A, B veya C".
func list(names []string, conjunction string) string {
	last := len(names) - 1
	if last < 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:last], ", ") + " " + conjunction + " " + names[last]
}

// Thousands writes a number that isn't negative with a dot between thousands.
func Thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}
