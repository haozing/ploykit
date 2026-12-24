package paypal

import "testing"

func TestPayPalZeroDecimalCurrencies(t *testing.T) {
	// JPY is zero-decimal in both ploykit and PayPal: 1 JPY = 1 minor unit.
	if got, err := formatPayPalAmount(4500, "JPY"); err != nil || got != "4500" {
		t.Fatalf("JPY format = %q, %v; want 4500", got, err)
	}
	if parsed := parsePayPalAmount("4500.00", "JPY"); parsed != 4500 {
		t.Fatalf("parsePayPalAmount(4500.00, JPY) = %d, want 4500", parsed)
	}
	// HUF/TWD are zero-decimal on PayPal's wire but ploykit stores them as
	// ISO 2-decimal minor units: 4500 HUF = 450000 minor units.
	for _, cur := range []string{"HUF", "TWD"} {
		got, err := formatPayPalAmount(450000, cur)
		if err != nil {
			t.Fatalf("formatPayPalAmount(%s): %v", cur, err)
		}
		if got != "4500" {
			t.Fatalf("%s formatted as %q, want whole-unit \"4500\"", cur, got)
		}
		if _, err := formatPayPalAmount(450050, cur); err == nil {
			t.Fatalf("formatPayPalAmount(%s) accepted fractional minor units", cur)
		}
		if parsed := parsePayPalAmount("4500.00", cur); parsed != 450000 {
			t.Fatalf("parsePayPalAmount(4500.00, %s) = %d, want 450000", cur, parsed)
		}
		if parsed := parsePayPalAmount("4500.50", cur); parsed != 0 {
			t.Fatalf("parsePayPalAmount(4500.50, %s) = %d, want 0 (not reconcilable)", cur, parsed)
		}
	}
	if got, err := formatPayPalAmount(1990, "USD"); err != nil || got != "19.90" {
		t.Fatalf("USD format = %q, %v; want 19.90", got, err)
	}
}
