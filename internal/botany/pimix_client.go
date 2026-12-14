package botany

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"home-keep/internal/cache"
)

const (
	stateTTL     = 20 * time.Second
	stateMaxAge  = 5 * time.Minute
	historyTTL   = time.Minute
	historyLimit = 32
)

type DHT11 struct {
	Temperature *float64 `json:"temp_c"`
	Humidity    *float64 `json:"humidity_pct"`
	Timestamp   int64    `json:"ts"`
}

type LDR struct {
	Analog    *int  `json:"analog"`
	Timestamp int64 `json:"ts"`
}

type State struct {
	DHT11         *DHT11    `json:"dht11"`
	LDR           *LDR      `json:"ldr"`
	MQTTConnected *bool     `json:"mqtt_connected"`
	FetchedAt     time.Time `json:"fetched_at"`
	DHT11Stale    bool      `json:"dht11_stale"`
	LDRStale      bool      `json:"ldr_stale"`
	Degraded      bool      `json:"degraded"`
}

type ClimateClient struct {
	base   url.URL
	client *http.Client
	redis  *cache.Redis

	mu       sync.Mutex
	latest   State
	retryAt  time.Time
	stateErr error
	history  map[HistoryQuery]cachedHistory
	fetches  singleflight.Group
}

func NewClimateClient(base *url.URL, redis *cache.Redis) *ClimateClient {
	return &ClimateClient{
		base: *base,
		client: &http.Client{
			Timeout: 2 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		redis:   redis,
		history: make(map[HistoryQuery]cachedHistory),
	}
}

func (c *ClimateClient) State(ctx context.Context) (State, error) {
	if state, err, ok := c.cachedState(); ok {
		return withFreshness(state), err
	}
	result := c.fetches.DoChan("state", func() (any, error) {
		if state, err, ok := c.cachedState(); ok {
			return state, err
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		var state State
		if raw, ok := c.redis.Get(ctx, "env:latest"); ok && json.Unmarshal(raw, &state) == nil {
			age := time.Since(state.FetchedAt)
			if age >= 0 && age < stateTTL {
				c.saveSnapshot(state)
				return state, nil
			}
		}

		state = State{}
		_, err := c.get(ctx, "/api/state", nil, &state)
		if err != nil {
			c.recordStateFailure(err)
			state, fallbackErr, _ := c.cachedState()
			return state, fallbackErr
		}
		state.FetchedAt = time.Now().UTC()
		var status struct {
			MQTTConnected *bool `json:"mqtt_connected"`
		}
		if _, err := c.get(ctx, "/api/status", nil, &status); err == nil {
			state.MQTTConnected = status.MQTTConnected
		}
		state.Degraded = state.MQTTConnected == nil
		c.saveSnapshot(state)
		if raw, err := json.Marshal(state); err == nil {
			c.redis.Set(ctx, "env:latest", raw, stateTTL)
		}
		return state, nil
	})
	select {
	case <-ctx.Done():
		return State{}, ctx.Err()
	case result := <-result:
		if result.Err != nil {
			return State{}, result.Err
		}
		return withFreshness(result.Val.(State)), nil
	}
}

func (c *ClimateClient) cachedState() (State, error, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	age := time.Since(c.latest.FetchedAt)
	if age < stateTTL {
		return c.latest, nil, true
	}
	if time.Now().Before(c.retryAt) {
		if age < stateMaxAge {
			state := c.latest
			state.Degraded = true
			return state, nil, true
		}
		return State{}, c.stateErr, true
	}
	return State{}, nil, false
}

func (c *ClimateClient) recordStateFailure(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.retryAt = time.Now().Add(stateTTL)
	c.stateErr = err
}

func (c *ClimateClient) saveSnapshot(state State) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.latest = state
	c.retryAt = time.Time{}
	c.stateErr = nil
}

func withFreshness(state State) State {
	now := time.Now().Unix()
	isStale := func(timestamp int64) bool {
		return timestamp <= 0 || timestamp < now-30 || timestamp > now+30
	}
	state.DHT11Stale = state.DHT11 == nil || state.DHT11.Temperature == nil ||
		state.DHT11.Humidity == nil || isStale(state.DHT11.Timestamp)
	state.LDRStale = state.LDR == nil || state.LDR.Analog == nil || isStale(state.LDR.Timestamp)
	return state
}

type HistoryQuery struct {
	Metric string
	Start  int64
	End    int64
	Agg    string
}

func parseHistoryQuery(values url.Values) (HistoryQuery, bool) {
	q := HistoryQuery{Metric: values.Get("metric"), Agg: values.Get("agg")}
	switch q.Metric {
	case "sensor_temp_c", "sensor_humidity_pct", "sensor_analog":
	default:
		return q, false
	}
	switch q.Agg {
	case "":
		q.Agg = "avg"
	case "avg", "min", "max", "last":
	default:
		return q, false
	}
	var err error
	q.Start, err = strconv.ParseInt(values.Get("start"), 10, 64)
	if err != nil || q.Start < 0 {
		return q, false
	}
	q.End, err = strconv.ParseInt(values.Get("end"), 10, 64)
	return q, err == nil && q.End > q.Start && q.End-q.Start <= 90*24*60*60
}

type History struct {
	Data     json.RawMessage
	Source   string
	Complete string
}

type cachedHistory struct {
	value   History
	expires time.Time
}

func (c *ClimateClient) History(ctx context.Context, query HistoryQuery) (History, error) {
	if value, ok := c.cachedHistory(query); ok {
		return value, nil
	}
	params := url.Values{
		"query": {fmt.Sprintf(`{__name__="%s"}`, query.Metric)},
		"start": {strconv.FormatInt(query.Start, 10)},
		"end":   {strconv.FormatInt(query.End, 10)},
		"agg":   {query.Agg},
	}
	result := c.fetches.DoChan(params.Encode(), func() (any, error) {
		if value, ok := c.cachedHistory(query); ok {
			return value, nil
		}
		var body json.RawMessage
		headers, err := c.get(context.WithoutCancel(ctx), "/api/history", params, &body)
		if err != nil {
			return nil, err
		}
		var envelope struct {
			Status string `json:"status"`
			Data   struct {
				ResultType string            `json:"resultType"`
				Result     []json.RawMessage `json:"result"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil || envelope.Status != "success" ||
			envelope.Data.ResultType != "matrix" || envelope.Data.Result == nil {
			return nil, errors.New("invalid pi-mix history response")
		}
		value := History{Data: body}
		switch source := headers.Get("X-History-Source"); source {
		case "raw", "15m", "1h":
			value.Source = source
		}
		switch complete := headers.Get("X-History-Complete"); complete {
		case "true", "false":
			value.Complete = complete
		}
		c.saveHistory(query, value)
		return value, nil
	})
	select {
	case <-ctx.Done():
		return History{}, ctx.Err()
	case result := <-result:
		if result.Err != nil {
			return History{}, result.Err
		}
		return result.Val.(History), nil
	}
}

func (c *ClimateClient) cachedHistory(query HistoryQuery) (History, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, found := c.history[query]
	return entry.value, found && time.Now().Before(entry.expires)
}

func (c *ClimateClient) saveHistory(query HistoryQuery, value History) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	var oldestKey HistoryQuery
	var oldest time.Time
	for key, entry := range c.history {
		if !now.Before(entry.expires) {
			delete(c.history, key)
		} else if oldest.IsZero() || entry.expires.Before(oldest) {
			oldestKey, oldest = key, entry.expires
		}
	}
	if len(c.history) >= historyLimit {
		delete(c.history, oldestKey)
	}
	c.history[query] = cachedHistory{value: value, expires: now.Add(historyTTL)}
}

func (c *ClimateClient) get(ctx context.Context, path string, params url.Values, output any) (http.Header, error) {
	u := c.base
	u.Path = path
	u.RawQuery = params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("pi-mix returned HTTP %d", resp.StatusCode)
	}
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(body) > limit {
		return nil, errors.New("pi-mix response exceeds size limit")
	}
	if !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		return nil, errors.New("pi-mix response must be a JSON object")
	}
	if err := json.Unmarshal(body, output); err != nil {
		return nil, err
	}
	return resp.Header, nil
}

func (c *ClimateClient) Healthy(ctx context.Context) bool {
	var status struct {
		Connected *bool `json:"mqtt_connected"`
	}
	_, err := c.get(ctx, "/api/status", nil, &status)
	return err == nil
}
