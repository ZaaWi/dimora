package botany

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"

	"testing"
	"time"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testClimate(handler http.HandlerFunc) *ClimateClient {
	base, _ := url.Parse("http://pi-mix.local")
	client := NewClimateClient(base, nil)
	client.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, r)
		return rec.Result(), nil
	})
	return client
}

func TestClimateStateCacheAndDegradation(t *testing.T) {
	stateCalls, statusCalls := 0, 0
	offline := false
	client := testClimate(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/state":
			stateCalls++
			if offline {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			fmt.Fprintf(w, `{"dht11":{"temp_c":26.9,"humidity_pct":53,"ts":%d},"ir":{"ts":1}}`, time.Now().Unix())
		case "/api/status":
			statusCalls++
			fmt.Fprint(w, `{"mqtt_connected":true}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	for range 2 {
		state, err := client.State(context.Background())
		if err != nil || state.DHT11Stale || !state.LDRStale || state.LDR != nil ||
			state.Degraded || state.MQTTConnected == nil || !*state.MQTTConnected {
			t.Fatalf("got %+v, error %v", state, err)
		}
	}
	if stateCalls != 1 || statusCalls != 1 {
		t.Fatalf("calls state=%d status=%d", stateCalls, statusCalls)
	}

	offline = true
	old, _, _ := client.cachedState()
	old.FetchedAt = time.Now().Add(-time.Minute)
	old.DHT11.Timestamp = old.FetchedAt.Unix()
	client.saveSnapshot(old)
	got, err := client.State(context.Background())
	if err != nil || !got.Degraded || !got.DHT11Stale {
		t.Fatalf("expected stale fallback, got %+v, error %v", got, err)
	}

	if state, err := client.State(context.Background()); err != nil || !state.Degraded || stateCalls != 2 {
		t.Fatalf("expected cached failure, got %+v, error %v, %d upstream calls", state, err, stateCalls)
	}

	old.FetchedAt = time.Now().Add(-time.Hour)
	client.saveSnapshot(old)
	if _, err := client.State(context.Background()); err == nil {
		t.Fatal("accepted expired state when upstream failed")
	}
}

func TestClimateHistoryContract(t *testing.T) {
	const body = `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"__name__":"sensor_temp_c","sensor":"dht11"},"values":[[1795300200,25.3]]}]}}`
	calls := 0
	client := testClimate(func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.URL.Path != "/api/history" || q.Get("query") != `{__name__="sensor_temp_c"}` ||
			q.Get("start") != "1795300000" || q.Get("end") != "1795400000" || q.Get("agg") != "avg" {
			t.Errorf("unexpected upstream history request %s", r.URL)
		}
		w.Header().Set("X-History-Source", "15m")
		w.Header().Set("X-History-Complete", "false")
		fmt.Fprint(w, body)
	})
	mux := http.NewServeMux()
	NewHandler(nil, client).RegisterRoutes(mux)
	for _, query := range []string{"?metric=sensor_temp_c&start=1795300000&end=1795400000", "?metric=sensor_temp_c&start=1795300000&end=1795400000&agg=avg"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/botany/climate/history"+query, nil))
		if rec.Code != 404 {
			t.Fatal("legacy climate history must not proxy raw data")
		}
		q, ok := parseHistoryQuery(httptest.NewRequest("GET", "/"+query, nil).URL.Query())
		if !ok {
			t.Fatal("invalid test query")
		}
		history, err := client.History(t.Context(), q)
		if err != nil || string(history.Data) != body || history.Source != "15m" || history.Complete != "false" {
			t.Fatal("invalid upstream history", err)
		}
	}
	for _, query := range []string{"metric=sensor_weight_kg&start=1&end=2", "metric=sensor_temp_c&start=1&end=9000000", "metric=sensor_temp_c&start=2&end=1", "metric=sensor_temp_c&start=1&end=2&agg=sum"} {
		if _, ok := parseHistoryQuery(httptest.NewRequest("GET", "/?"+query, nil).URL.Query()); ok {
			t.Fatal("accepted invalid history query")
		}
	}
	if calls != 1 {
		t.Errorf("sent %d upstream history requests, want 1", calls)
	}
}
