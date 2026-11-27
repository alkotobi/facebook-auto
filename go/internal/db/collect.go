package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

type PagePost struct {
	FBPostID      string          `json:"fb_post_id"`
	PageID        string          `json:"page_id"`
	Message       string          `json:"message,omitempty"`
	CreatedTime   string          `json:"created_time,omitempty"`
	PermalinkURL  string          `json:"permalink_url,omitempty"`
	FullPicture   string          `json:"full_picture,omitempty"`
	Attachments   json.RawMessage `json:"attachments_json,omitempty"`
	Metrics       json.RawMessage `json:"metrics_json,omitempty"`
	Raw           json.RawMessage `json:"raw_json,omitempty"`
	FirstSeenAt   string          `json:"first_seen_at"`
	LastSeenAt    string          `json:"last_seen_at"`
	LastExtracted string          `json:"last_extracted_at,omitempty"`
}

type PostInsight struct {
	ID                  int64           `json:"id"`
	FBPostID            string          `json:"fb_post_id"`
	Kind                string          `json:"kind"`
	Title               string          `json:"title,omitempty"`
	Summary             string          `json:"summary,omitempty"`
	CarBrand            string          `json:"car_brand,omitempty"`
	CarModel            string          `json:"car_model,omitempty"`
	CarTrimOrVersion    string          `json:"car_trim_or_version,omitempty"`
	CarYear             *int            `json:"car_year,omitempty"`
	CarCondition        string          `json:"car_condition,omitempty"`
	MileageKM           *float64        `json:"mileage_km,omitempty"`
	Powertrain          string          `json:"powertrain,omitempty"`
	PriceValue          *float64        `json:"price_value,omitempty"`
	PriceCurrency       string          `json:"price_currency,omitempty"`
	PriceType           string          `json:"price_type,omitempty"`
	PriceTermRaw        string          `json:"price_term_raw,omitempty"`
	PriceIncludes       string          `json:"price_includes,omitempty"`
	OriginPort          string          `json:"origin_port,omitempty"`
	DestinationPort     string          `json:"destination_port,omitempty"`
	RegulationStatus    string          `json:"regulation_status,omitempty"`
	RegulationReference string          `json:"regulation_reference,omitempty"`
	EffectiveDate       string          `json:"effective_date,omitempty"`
	Relevant            bool            `json:"relevant"`
	Market              string          `json:"market,omitempty"`
	Confidence          *float64        `json:"confidence,omitempty"`
	SourceText          string          `json:"source_text,omitempty"`
	NeedsReview         bool            `json:"needs_review"`
	ReviewNote          string          `json:"review_note,omitempty"`
	Extractor           string          `json:"extractor,omitempty"`
	Raw                 json.RawMessage `json:"raw_json,omitempty"`
	CreatedAt           string          `json:"created_at"`
}

func (s *Store) UpsertPagePost(ctx context.Context, p PagePost) error {
	now := nowISO()
	if p.FirstSeenAt == "" {
		p.FirstSeenAt = now
	}
	if p.LastSeenAt == "" {
		p.LastSeenAt = now
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO page_posts(fb_post_id,page_id,message,created_time,permalink_url,full_picture,attachments_json,metrics_json,raw_json,first_seen_at,last_seen_at,last_extracted_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,COALESCE(NULLIF(?,''),NULL))
		ON CONFLICT(fb_post_id) DO UPDATE SET
			page_id=excluded.page_id,
			message=excluded.message,
			created_time=excluded.created_time,
			permalink_url=excluded.permalink_url,
			full_picture=excluded.full_picture,
			attachments_json=excluded.attachments_json,
			metrics_json=excluded.metrics_json,
			raw_json=excluded.raw_json,
			last_seen_at=excluded.last_seen_at`, p.FBPostID, p.PageID, p.Message, p.CreatedTime, p.PermalinkURL, p.FullPicture, bytesOrNil(p.Attachments), bytesOrNil(p.Metrics), bytesOrNil(p.Raw), p.FirstSeenAt, p.LastSeenAt, p.LastExtracted)
	return err
}

func bytesOrNil(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return string(b)
}

func (s *Store) ListPagePosts(ctx context.Context, limit int) ([]PagePost, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT fb_post_id,page_id,COALESCE(message,''),COALESCE(created_time,''),COALESCE(permalink_url,''),COALESCE(full_picture,''),COALESCE(attachments_json,''),COALESCE(metrics_json,''),COALESCE(raw_json,''),first_seen_at,last_seen_at,COALESCE(last_extracted_at,'') FROM page_posts ORDER BY COALESCE(NULLIF(created_time,''), last_seen_at) DESC, fb_post_id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PagePost
	for rows.Next() {
		var p PagePost
		var att, met, raw string
		if err := rows.Scan(&p.FBPostID, &p.PageID, &p.Message, &p.CreatedTime, &p.PermalinkURL, &p.FullPicture, &att, &met, &raw, &p.FirstSeenAt, &p.LastSeenAt, &p.LastExtracted); err != nil {
			return nil, err
		}
		if att != "" {
			p.Attachments = json.RawMessage(att)
		}
		if met != "" {
			p.Metrics = json.RawMessage(met)
		}
		if raw != "" {
			p.Raw = json.RawMessage(raw)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) GetPagePost(ctx context.Context, id string) (*PagePost, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT fb_post_id,page_id,COALESCE(message,''),COALESCE(created_time,''),COALESCE(permalink_url,''),COALESCE(full_picture,''),COALESCE(attachments_json,''),COALESCE(metrics_json,''),COALESCE(raw_json,''),first_seen_at,last_seen_at,COALESCE(last_extracted_at,'') FROM page_posts WHERE fb_post_id=?`, id)
	var p PagePost
	var att, met, raw string
	err := row.Scan(&p.FBPostID, &p.PageID, &p.Message, &p.CreatedTime, &p.PermalinkURL, &p.FullPicture, &att, &met, &raw, &p.FirstSeenAt, &p.LastSeenAt, &p.LastExtracted)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if att != "" {
		p.Attachments = json.RawMessage(att)
	}
	if met != "" {
		p.Metrics = json.RawMessage(met)
	}
	if raw != "" {
		p.Raw = json.RawMessage(raw)
	}
	return &p, nil
}

func (s *Store) ReplacePostInsights(ctx context.Context, fbPostID, extractor string, insights []PostInsight) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM post_insights WHERE fb_post_id=? AND extractor=?`, fbPostID, extractor); err != nil {
		return err
	}
	now := nowISO()
	for _, in := range insights {
		if in.Kind == "" {
			in.Kind = "other"
		}
		raw := bytesOrNil(in.Raw)
		rel := 0
		if in.Relevant {
			rel = 1
		}
		nr := 0
		if in.NeedsReview {
			nr = 1
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO post_insights(fb_post_id,kind,title,summary,car_brand,car_model,car_trim_or_version,car_year,car_condition,mileage_km,powertrain,price_value,price_currency,price_type,price_term_raw,price_includes,origin_port,destination_port,regulation_status,regulation_reference,effective_date,relevant,market,confidence,source_text,needs_review,review_note,extractor,raw_json,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			fbPostID, in.Kind, in.Title, in.Summary, in.CarBrand, in.CarModel, in.CarTrimOrVersion, in.CarYear, in.CarCondition, in.MileageKM, in.Powertrain,
			in.PriceValue, in.PriceCurrency, in.PriceType, in.PriceTermRaw, in.PriceIncludes, in.OriginPort, in.DestinationPort,
			in.RegulationStatus, in.RegulationReference, in.EffectiveDate, rel, in.Market, in.Confidence, in.SourceText, nr, in.ReviewNote, extractor, raw, now)
		if err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE page_posts SET last_extracted_at=? WHERE fb_post_id=?`, now, fbPostID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ListPostInsights(ctx context.Context, kind string, limit int) ([]PostInsight, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id,fb_post_id,kind,COALESCE(title,''),COALESCE(summary,''),COALESCE(car_brand,''),COALESCE(car_model,''),COALESCE(car_trim_or_version,''),car_year,COALESCE(car_condition,''),mileage_km,COALESCE(powertrain,''),price_value,COALESCE(price_currency,''),COALESCE(price_type,''),COALESCE(price_term_raw,''),COALESCE(price_includes,''),COALESCE(origin_port,''),COALESCE(destination_port,''),COALESCE(regulation_status,''),COALESCE(regulation_reference,''),COALESCE(effective_date,''),COALESCE(relevant,1),COALESCE(market,''),confidence,COALESCE(source_text,''),COALESCE(needs_review,0),COALESCE(review_note,''),COALESCE(extractor,''),COALESCE(raw_json,''),created_at FROM post_insights`
	args := []any{}
	if kind != "" {
		q += ` WHERE kind=?`
		args = append(args, kind)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PostInsight
	for rows.Next() {
		var in PostInsight
		var price, conf, mileage sql.NullFloat64
		var year sql.NullInt64
		var raw string
		var rel, nr int
		if err := rows.Scan(&in.ID, &in.FBPostID, &in.Kind, &in.Title, &in.Summary, &in.CarBrand, &in.CarModel, &in.CarTrimOrVersion, &year, &in.CarCondition, &mileage, &in.Powertrain, &price, &in.PriceCurrency, &in.PriceType, &in.PriceTermRaw, &in.PriceIncludes, &in.OriginPort, &in.DestinationPort, &in.RegulationStatus, &in.RegulationReference, &in.EffectiveDate, &rel, &in.Market, &conf, &in.SourceText, &nr, &in.ReviewNote, &in.Extractor, &raw, &in.CreatedAt); err != nil {
			return nil, err
		}
		in.Relevant = rel != 0
		in.NeedsReview = nr != 0
		if year.Valid {
			v := int(year.Int64)
			in.CarYear = &v
		}
		if mileage.Valid {
			v := mileage.Float64
			in.MileageKM = &v
		}
		if price.Valid {
			v := price.Float64
			in.PriceValue = &v
		}
		if conf.Valid {
			v := conf.Float64
			in.Confidence = &v
		}
		if raw != "" {
			in.Raw = json.RawMessage(raw)
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

func (s *Store) MarkPostExtracted(ctx context.Context, fbPostID string, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE page_posts SET last_extracted_at=? WHERE fb_post_id=?`, at.UTC().Format(time.RFC3339Nano), fbPostID)
	return err
}

func (s *Store) ClearCollectedPosts(ctx context.Context) (posts int64, insights int64, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM post_insights`)
	if err != nil {
		return 0, 0, err
	}
	insights, _ = res.RowsAffected()
	res, err = tx.ExecContext(ctx, `DELETE FROM page_posts`)
	if err != nil {
		return 0, 0, err
	}
	posts, _ = res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return posts, insights, nil
}
