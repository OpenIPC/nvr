package agentmcp

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/jwtauth/v5"
	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v2/jwt"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nvr/backend/internal/api/middleware"
	"github.com/nvr/backend/internal/domain"
)

// adminUser is enough for every permission check: the admin role is
// allowed everything by domain.User.HasPermission.
func adminUser() *domain.User { return &domain.User{Role: domain.RoleAdmin} }

// viewerUser has no rights at all unless they are listed.
func viewerUser(perms ...string) *domain.User {
	m := map[string]any{}
	for _, p := range perms {
		m[p] = true
	}
	return &domain.User{Role: domain.RoleViewer, Permissions: m}
}

func withUser(ctx context.Context, u *domain.User) context.Context {
	return middleware.ContextWithUser(ctx, u)
}

// okJSON answers a fixed JSON body and records that it was called.
func okJSON(called *bool, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if called != nil {
			*called = true
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}
}

func TestCamerasListRefusesWithoutPermission(t *testing.T) {
	called := false
	o := Options{CamerasList: okJSON(&called, `{"cameras":[]}`)}
	ctx := withUser(context.Background(), viewerUser())
	if _, _, err := o.camerasList(ctx, nil, camerasListIn{}); err == nil {
		t.Fatal("expected a permission error")
	}
	if called {
		t.Fatal("the handler must not run without the permission")
	}
}

func TestCamerasListPassesTheHandlerResult(t *testing.T) {
	o := Options{CamerasList: okJSON(nil, `{"cameras":[{"id":"c1","name":"Гостиная"}],"total":1}`)}
	ctx := withUser(context.Background(), adminUser())
	_, res, err := o.camerasList(ctx, nil, camerasListIn{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	m, _ := res.(map[string]any)
	if m["total"] != float64(1) {
		t.Fatalf("handler result not passed through: %#v", res)
	}
}

type camStub []domain.Camera

func (c camStub) List(context.Context) ([]domain.Camera, error) { return c, nil }

func TestEventsListBuildsTheQueryFromAName(t *testing.T) {
	id := uuid.New()
	var got string
	o := Options{
		Cameras: camStub{{ID: id, Name: "Гостиная"}},
		EventsList: func(w http.ResponseWriter, r *http.Request) {
			got = r.URL.RawQuery
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"events":[],"total":0}`)
		},
	}
	ctx := withUser(context.Background(), adminUser())
	_, _, err := o.eventsList(ctx, nil, eventsListIn{Camera: "гостиная", From: "2026-12-07", ObjectClass: "person", PageSize: 5})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"camera_id=" + id.String(), "from=2026-12-07", "object_class=person", "page_size=5"} {
		if !strings.Contains(got, want) {
			t.Errorf("query %q does not contain %q", got, want)
		}
	}
}

func TestEventsListRefusesAnUnknownCamera(t *testing.T) {
	o := Options{Cameras: camStub{{ID: uuid.New(), Name: "Кухня"}}}
	ctx := withUser(context.Background(), adminUser())
	if _, _, err := o.eventsList(ctx, nil, eventsListIn{Camera: "гараж"}); err == nil {
		t.Fatal("expected an error for an unknown camera")
	}
}

func TestFaceAppearancesResolvesThePersonName(t *testing.T) {
	faceID := uuid.New()
	var gotPath string
	o := Options{
		FacesList: okJSON(nil, `{"faces":[{"id":"`+faceID.String()+`","name":"Катя"}],"total":1}`),
		FaceAppearances: func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"appearances":[]}`)
		},
	}
	ctx := withUser(context.Background(), adminUser())
	if _, _, err := o.faceAppearances(ctx, nil, faceAppearancesIn{Person: "катя", Days: 7}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(gotPath, faceID.String()) {
		t.Fatalf("path %q does not carry the resolved face id %s", gotPath, faceID)
	}
}

func TestWatchCreateNeedsManageAndForcesPush(t *testing.T) {
	var body string
	h := func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":"x"}`)
	}
	o := Options{WatchCreate: h}

	ctx := withUser(context.Background(), viewerUser(domain.PermEventsView))
	if _, _, err := o.watchTaskCreate(ctx, nil, watchCreateIn{Title: "x"}); err == nil {
		t.Fatal("expected a permission error for a view-only user")
	}

	ctx = withUser(context.Background(), adminUser())
	if _, _, err := o.watchTaskCreate(ctx, nil, watchCreateIn{Title: "номер 132", ObjectClasses: []string{"car"}}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(body, `"channel":"push"`) {
		t.Fatalf("channel push not forced: %s", body)
	}
	if !strings.Contains(body, `"object_classes":["car"]`) {
		t.Fatalf("criteria not forwarded: %s", body)
	}
}

func TestMediaURLIsShortLivedAndKeepsTheCaller(t *testing.T) {
	ta := jwtauth.New("HS256", []byte("test-secret"), nil)
	o := Options{TokenAuth: ta, PublicURL: "http://nvr.local"}

	tok := jwt.New()
	_ = tok.Set("user_id", "u-1")
	_ = tok.Set("role", "admin")
	ctx := jwtauth.NewContext(context.Background(), tok, nil)

	link, err := o.mediaURL(ctx, "local:/nvr/video/a b.mp4")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(link, "path=local%3A%2Fnvr%2Fvideo%2Fa+b.mp4") {
		t.Fatalf("path not escaped: %s", link)
	}
	raw := link[strings.Index(link, "jwt=")+4:]
	verified, err := jwtauth.VerifyToken(ta, raw)
	if err != nil {
		t.Fatalf("minted token does not verify: %v", err)
	}
	if lifetime := verified.Expiration().Sub(verified.IssuedAt()); lifetime != 5*time.Minute {
		t.Fatalf("lifetime = %s, want 5m", lifetime)
	}
	if uid, _ := verified.Get("user_id"); uid != "u-1" {
		t.Fatalf("claims not carried: %v", uid)
	}
}

func TestFindCameraMatchesIDNameAndPart(t *testing.T) {
	id := uuid.New()
	o := Options{Cameras: camStub{{ID: id, Name: "Гостиная"}, {ID: uuid.New(), Name: "Кухня"}}}
	ctx := context.Background()
	for _, ref := range []string{id.String(), "гостиная", "ГОСТИ"} {
		cam, err := o.findCamera(ctx, ref)
		if err != nil || cam.ID != id {
			t.Fatalf("findCamera(%q) = %v, %v", ref, cam, err)
		}
	}
}

func TestServerListsAllTools(t *testing.T) {
	ctx := context.Background()
	server := NewServer(Options{})
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "v0"}, nil)
	t1, t2 := mcp.NewInMemoryTransports()
	go func() { _, _ = server.Connect(ctx, t1, nil) }()
	cs, err := client.Connect(ctx, t2, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer cs.Close()

	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list tools: %v", err)
	}
	names := map[string]bool{}
	for _, tool := range res.Tools {
		names[tool.Name] = true
	}
	for _, want := range []string{"cameras_list", "camera_snapshot", "camera_clip", "events_list",
		"faces_list", "face_appearances", "archive_search", "assistant_ask",
		"watch_tasks_list", "watch_task_create", "watch_task_update", "watch_task_delete"} {
		if !names[want] {
			t.Errorf("tool %q missing", want)
		}
	}
}

// silence an unused import when the file is edited piecemeal
