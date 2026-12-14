package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"home-keep/internal/auth"
	"home-keep/internal/botany"
	"home-keep/internal/chores"
	"home-keep/internal/httpx"
	"home-keep/internal/inventory"
	"home-keep/internal/vitals"
)

const (
	testPlantID = "7046692d-f510-4ca8-94f6-f386c2234b38"
	testAliceID = "ba5c436f-663e-43d5-bc96-29b0116f0c14"
	testBobID   = "c182d08a-9dc2-4119-8008-608c7b9ac87a"
	testRoomID  = "d0032476-9996-463d-a8eb-8bd1a9fd5288"
)

type sessionFake struct {
	*auth.Store
	workspaces map[[32]byte]auth.Workspace
}

func (s sessionFake) Resolve(_ context.Context, hash [32]byte) (auth.Workspace, error) {
	if ws, ok := s.workspaces[hash]; ok {
		return ws, nil
	}
	return auth.Workspace{}, errors.New("unexpected token")
}

type plantFake struct {
	*botany.Store
	records map[string]botany.Plant
}

func (p plantFake) CreatePlant(_ context.Context, ws string, input botany.PlantInput) (botany.Plant, error) {
	plant := botany.Plant{ID: testPlantID, PlantInput: input}
	p.records[ws] = plant
	return plant, nil
}

func (p plantFake) Plant(_ context.Context, ws, id string) (botany.Plant, error) {
	if plant, ok := p.records[ws]; ok && plant.ID == id {
		return plant, nil
	}
	return botany.Plant{}, pgx.ErrNoRows
}

type itemFake struct {
	*inventory.Store
	lastWorkspace string
	lastFilter    inventory.ItemFilter
	lastPage      httpx.Page
	lastInput     inventory.ItemInput
}

func (i *itemFake) Items(_ context.Context, ws string, filter inventory.ItemFilter, page httpx.Page) ([]inventory.Item, error) {
	i.lastWorkspace, i.lastFilter, i.lastPage = ws, filter, page
	return []inventory.Item{}, nil
}

func (i *itemFake) CreateItem(_ context.Context, ws string, input inventory.ItemInput) (inventory.Item, error) {
	i.lastWorkspace, i.lastInput = ws, input
	return inventory.Item{Name: input.Name, Tags: input.Tags}, nil
}

func apiRequest(router http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://home-keep.pi"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

func TestDomainHandlersScopeRequestsToSelectedWorkspace(t *testing.T) {
	plants := plantFake{records: make(map[string]botany.Plant)}
	sessions := sessionFake{workspaces: make(map[[32]byte]auth.Workspace)}
	issue := func(workspace string) string {
		raw := sha256.Sum256([]byte(workspace))
		sessions.workspaces[sha256.Sum256(raw[:])] = auth.Workspace{ID: workspace, Kind: auth.Personal, UserID: workspace}
		return base64.RawURLEncoding.EncodeToString(raw[:])
	}
	alice, bob := issue(testAliceID), issue(testBobID)
	items := &itemFake{}
	router := New(Options{Policy: familyFixture{}, PublicOrigin: "http://home-keep.pi", PublicHost: "home-keep.pi"},
		auth.NewHandler(sessions, true), botany.NewHandler(plants, nil), inventory.NewHandler(items),
		chores.NewHandler(nil), vitals.NewHandler(nil))

	const plantsPath = "/api/v1/botany/plants"
	for _, test := range []struct {
		method, path, token, body, expect string
		status                            int
	}{
		{"POST", plantsPath, alice, `{"name":" Monstera "}`, `"name":"Monstera"`, 201},
		{"GET", plantsPath + "/" + testPlantID, "", "", "", 404},
		{"GET", plantsPath + "/" + testPlantID, bob, "", "", 404},
		{"GET", plantsPath + "/" + testPlantID, alice, "", "Monstera", 200},
		{"POST", plantsPath, "", `{"name":"Shared fern"}`, "Shared fern", 201},
		{"GET", plantsPath + "/" + testPlantID, "", "", "Shared fern", 200},
		{"GET", plantsPath + "/" + testPlantID, alice, "", "Monstera", 200},
		{"GET", plantsPath + "/bad-uuid", "", "", "", 400},
		{"POST", plantsPath, "", `{"name":"Plant","workspace_id":"other"}`, "", 400},
		{"POST", plantsPath, "", `null`, "", 400},
		{"POST", plantsPath, "", `{"name":"Fern"} {}`, "", 400},
		{"POST", plantsPath + "/" + testPlantID + "/schedules", "", `{"action":"water","interval_days":0}`, "", 400},
	} {
		res := apiRequest(router, test.method, test.path, test.token, test.body)
		if res.Code != test.status || !strings.Contains(res.Body.String(), test.expect) {
			t.Errorf("%s %s: got %d %s, want %d containing %q", test.method, test.path, res.Code, res.Body, test.status, test.expect)
		}
	}

	const inventoryPath = "/api/v1/inventory/items"
	res := apiRequest(router, "POST", inventoryPath, alice, `{"location_id":"`+testRoomID+`","name":" Bolts ","quantity":2,"tags":[" Tools ","tools"]}`)
	if res.Code != 201 || items.lastWorkspace != testAliceID || items.lastInput.Name != "Bolts" ||
		len(items.lastInput.Tags) != 1 || items.lastInput.Tags[0] != "tools" {
		t.Fatalf("unexpected create response %d %s, store received %+v", res.Code, res.Body, items.lastInput)
	}
	res = apiRequest(router, "GET", inventoryPath+"?q=bolts&tag=Tools&low_stock=true&limit=8&offset=2&location_id="+testRoomID, bob, "")
	if res.Code != 200 || items.lastWorkspace != testBobID ||
		items.lastFilter != (inventory.ItemFilter{Query: "bolts", Tag: "tools", LowStock: true, LocationID: testRoomID}) ||
		items.lastPage != (httpx.Page{Limit: 8, Offset: 2}) {
		t.Fatalf("unexpected search response %d %s, store received %+v %+v", res.Code, res.Body, items.lastFilter, items.lastPage)
	}

	res = apiRequest(router, "POST", inventoryPath, "", `{"location_id":"`+testRoomID+`","name":"Bolts"}`)
	if res.Code != 400 {
		t.Errorf("accepted missing quantity: %d %s", res.Code, res.Body)
	}
}

func TestRouterHealthAndAPIBoundary(t *testing.T) {
	dbDown := true
	router := New(Options{
		Build: "test", PublicOrigin: "https://home-keep.pi", PublicHost: "home-keep.pi",
		PublicOriginAliases: []*url.URL{{Scheme: "https", Host: "dimora.pi"}},
		CheckReady: func(context.Context) error {
			if dbDown {
				return errors.New("database down")
			}
			return nil
		},
	}, auth.NewHandler(&auth.Store{}, false), botany.NewHandler(nil, nil), inventory.NewHandler(nil),
		chores.NewHandler(nil), vitals.NewHandler(nil))

	for _, test := range []struct {
		url, origin, proto string
		status             int
	}{
		{"http://pod/healthz", "", "", 200},
		{"http://pod/readyz", "", "", 503},
		{"http://attacker.test/api/v1/workspace", "", "", 421},
		{"https://home-keep.pi/api/v1/workspace", "https://attacker.test", "", 403},
		{"http://home-keep.pi/api/v1/workspace", "", "", 403},
		{"http://home-keep.pi/api/v1/workspace", "", "https", 200},
		{"https://home-keep.pi/api/v1/workspace", "https://home-keep.pi", "", 200},
		{"https://dimora.pi/api/v1/workspace", "https://dimora.pi", "", 200},
		{"https://dimora.pi/api/v1/workspace", "https://home-keep.pi", "", 403},
		{"https://home-keep.pi/api/v1/workspace", "https://dimora.pi", "", 403},
		{"http://dimora.pi/api/v1/workspace", "", "", 403},
		{"https://home-keep.pi/api/v1/not-a-route", "", "", 404},
	} {
		req := httptest.NewRequest("GET", test.url, nil)
		if test.origin != "" {
			req.Header.Set("Origin", test.origin)
		}
		if test.proto != "" {
			req.Header.Set("X-Forwarded-Proto", test.proto)
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if res.Code != test.status || res.Header().Get("Cache-Control") != "no-store" ||
			res.Header().Get("X-HomeKeep-Build") != "test" {
			t.Errorf("%s got %d %s, want %d with build and cache headers", test.url, res.Code, res.Body, test.status)
		}
	}
	dbDown = false
	res := apiRequest(router, "GET", "/readyz", "", "")
	if res.Code != 200 {
		t.Errorf("ready database returned %d", res.Code)
	}
}
