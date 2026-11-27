package db

import (
	"context"
	"encoding/json"
	"testing"
)

func TestUpsertPagePostAndInsights(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	p := PagePost{FBPostID: "1_2", PageID: "1", Message: "Chery Tiggo 4 Pro 3.2M DZD", CreatedTime: "2026-11-27T10:00:00Z", PermalinkURL: "https://fb/1_2", Raw: json.RawMessage(`{"id":"1_2"}`)}
	if err := s.UpsertPagePost(ctx, p); err != nil {
		t.Fatal(err)
	}
	p.Message = "updated"
	if err := s.UpsertPagePost(ctx, p); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPagePost(ctx, "1_2")
	if err != nil || got == nil {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	if got.Message != "updated" {
		t.Fatalf("message=%q", got.Message)
	}
	price := 3200000.0
	conf := 0.9
	year := 2024
	ins := []PostInsight{{Kind: "price_offer", CarBrand: "Chery", CarModel: "Tiggo 4 Pro", CarYear: &year, CarCondition: "new", PriceValue: &price, PriceCurrency: "DZD", PriceType: "CFR", Relevant: true, NeedsReview: true, ReviewNote: "missing term", Confidence: &conf, SourceText: got.Message}}
	if err := s.ReplacePostInsights(ctx, "1_2", "chatgpt", ins); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListPostInsights(ctx, "price_offer", 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	if list[0].CarBrand != "Chery" || list[0].PriceType != "CFR" || !list[0].NeedsReview || list[0].CarYear == nil || *list[0].CarYear != 2024 {
		t.Fatalf("ins=%+v", list[0])
	}
}
