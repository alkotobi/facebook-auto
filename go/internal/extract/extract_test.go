package extract

import "testing"

func TestNormalizeKind(t *testing.T) {
	if normalizeKind("price") != "price_offer" {
		t.Fatal("price")
	}
	if normalizeKind("NEWS") != "market_info" {
		t.Fatal("news")
	}
	if normalizeKind("") != "other" {
		t.Fatal("empty")
	}
	if normalizeKind("customs_tax") != "customs_tax" {
		t.Fatal("customs_tax")
	}
}
