package inventory

import (
	"strings"
	"time"

	"home-keep/internal/httpx"
)

type LocationInput struct {
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`
	ParentID *string `json:"parent_id"`
}

func (l *LocationInput) validate() bool {
	l.Name = strings.TrimSpace(l.Name)
	if !httpx.ValidText(l.Name, 1, 120) {
		return false
	}
	switch l.Kind {
	case "room":
		return l.ParentID == nil
	case "shelf", "cabinet", "container", "bin":
		return l.ParentID != nil && httpx.UUID(*l.ParentID)
	default:
		return false
	}
}

type Location struct {
	ID string `json:"id"`
	LocationInput
}

type ItemInput struct {
	LocationID        string   `json:"location_id"`
	Name              string   `json:"name"`
	Description       string   `json:"description"`
	Quantity          *int32   `json:"quantity"`
	LowStockThreshold *int32   `json:"low_stock_threshold"`
	Tags              []string `json:"tags"`
}

func (i *ItemInput) validate() bool {
	i.Name = strings.TrimSpace(i.Name)
	if !httpx.UUID(i.LocationID) || !httpx.ValidText(i.Name, 1, 120) ||
		!httpx.ValidText(i.Description, 0, 4000) || i.Quantity == nil || *i.Quantity < 0 ||
		(i.LowStockThreshold != nil && *i.LowStockThreshold < 0) || len(i.Tags) > 20 {
		return false
	}
	tags := make([]string, 0, len(i.Tags))
	seen := make(map[string]bool, len(i.Tags))
	for _, raw := range i.Tags {
		tag := normalizeTag(raw)
		if !httpx.ValidText(tag, 1, 40) {
			return false
		}
		if !seen[tag] {
			tags = append(tags, tag)
			seen[tag] = true
		}
	}
	i.Tags = tags
	return true
}

func normalizeTag(tag string) string { return strings.ToLower(strings.TrimSpace(tag)) }

type Item struct {
	ID                string    `json:"id"`
	LocationID        string    `json:"location_id"`
	Name              string    `json:"name"`
	Description       string    `json:"description"`
	Quantity          int32     `json:"quantity"`
	LowStockThreshold *int32    `json:"low_stock_threshold"`
	Tags              []string  `json:"tags"`
	LowStock          bool      `json:"low_stock"`
	CreatedAt         time.Time `json:"created_at"`
}

type ItemFilter struct {
	Query      string
	Tag        string
	LocationID string
	LowStock   bool
}
