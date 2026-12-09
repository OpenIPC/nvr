package mqtt

import (
	"testing"

	"github.com/google/uuid"
)

func TestCameraSlug(t *testing.T) {
	cases := []struct{ name, want string }{
		{"Прихожая", "prihozhaya"},
		{"Front Door", "front_door"},
		{"cam #1", "cam_1"},
		{"Ёлка", "elka"},
	}
	for _, c := range cases {
		if got := CameraSlug(c.name, uuid.Nil); got != c.want {
			t.Errorf("CameraSlug(%q) = %q, want %q", c.name, got, c.want)
		}
	}
	id := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	if got := CameraSlug("", id); got != "cam_11111111" {
		t.Errorf("CameraSlug(\"\", id) = %q, want cam_11111111", got)
	}
	if got := CameraSlug("  ", id); got != "cam_11111111" {
		t.Errorf("CameraSlug(\"  \", id) = %q, want cam_11111111", got)
	}
}

func TestCameraSlugsDeduplicates(t *testing.T) {
	id1 := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	id2 := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	got := CameraSlugs([]CameraInfo{{ID: id1, Name: "Двор"}, {ID: id2, Name: "двор"}})
	if got[id1] == got[id2] {
		t.Fatalf("slug совпал у двух камер: %q", got[id1])
	}
	// Порядок списка не должен влиять на результат.
	rev := CameraSlugs([]CameraInfo{{ID: id2, Name: "двор"}, {ID: id1, Name: "Двор"}})
	if rev[id1] != got[id1] || rev[id2] != got[id2] {
		t.Fatalf("результат зависит от порядка: %v vs %v", got, rev)
	}
	if got[id1] != "dvor" {
		t.Fatalf("первый по UUID должен получить чистый slug, got %q", got[id1])
	}
}
