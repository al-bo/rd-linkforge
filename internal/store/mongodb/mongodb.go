package mongodb

import (
	"context"
	"fmt"
	"time"

	"github.com/al-bo/rd-linkforge/internal/click"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

var _ click.Store = (*ClickStore)(nil)

type clickDocument struct {
	Code      string    `bson:"code"`
	At        time.Time `bson:"ts"`
	IPHash    string    `bson:"ip_hash"`
	Referer   string    `bson:"referer"`
	UserAgent string    `bson:"user_agent"`
	Country   string    `bson:"country"`
}

// ClickStore stores clicks in MongoDB and is safe for concurrent use.
type ClickStore struct {
	collection *mongo.Collection
}

// NewClickStore uses the collection "clicks" of db.
func NewClickStore(db *mongo.Database) *ClickStore {
	return &ClickStore{
		collection: db.Collection("clicks"),
	}
}

// EnsureIndexes creates the indexes that are missing. It can run again.
func (s *ClickStore) EnsureIndexes(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("mongo: EnsureIndexes: %w", err)
	}

	indexes := []mongo.IndexModel{
		{
			Keys: bson.D{
				{Key: "code", Value: 1},
				{Key: "ts", Value: 1},
			},
		},
		{
			Keys: bson.D{
				{Key: "ts", Value: 1},
			},
			Options: options.Index().
				SetExpireAfterSeconds(90 * 24 * 60 * 60),
		},
	}

	_, err := s.collection.Indexes().CreateMany(ctx, indexes)

	if err != nil {
		return fmt.Errorf("mongo: EnsureIndexes: %w", err)
	}

	return nil
}

func (s *ClickStore) Append(ctx context.Context, batch []click.Click) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("mongo: append: %w", err)
	}

	if len(batch) == 0 {
		return nil
	}

	docs := make([]any, len(batch))

	for i, c := range batch {
		d := clickDocument{
			Code:      c.Code,
			At:        c.At.UTC(),
			IPHash:    c.IPHash,
			Referer:   c.Referer,
			UserAgent: c.UserAgent,
			Country:   c.Country,
		}
		docs[i] = d
	}

	_, err := s.collection.InsertMany(ctx, docs)

	if err != nil {
		return fmt.Errorf("mongo: append: %w", err)
	}

	return nil
}
func (s *ClickStore) Range(ctx context.Context, code string, w click.Window) ([]click.Click, error) {
	if err := ctx.Err(); err != nil {
		return []click.Click{}, fmt.Errorf("mongo: range: %w", err)
	}

	filter := bson.M{
		"code": code,
		"ts": bson.M{
			"$gte": w.From.UTC(),
			"$lt":  w.To.UTC(),
		},
	}
	opts := options.Find().SetSort(bson.D{
		{Key: "ts", Value: 1},
	})

	cursor, err := s.collection.Find(ctx, filter, opts)

	if err != nil {
		return []click.Click{}, fmt.Errorf("mongo: range: %w", err)
	}

	var docs []clickDocument

	if err := cursor.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("mongo: range: %w", err)
	}

	if len(docs) == 0 {
		return []click.Click{}, nil
	}

	clicks := make([]click.Click, len(docs))

	for i, d := range docs {
		c := click.Click{
			Code:      d.Code,
			At:        d.At.UTC(),
			IPHash:    d.IPHash,
			Referer:   d.Referer,
			UserAgent: d.UserAgent,
			Country:   d.Country,
		}

		clicks[i] = c
	}

	return clicks, nil
}
