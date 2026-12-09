package mqtt

import "testing"

func TestTopics(t *testing.T) {
	tp := NewTopics("nvr")
	cases := map[string]string{
		tp.Available():                            "nvr/available",
		tp.Events():                               "nvr/events",
		tp.TrackedObjectUpdate():                  "nvr/tracked_object_update",
		tp.Stats():                                "nvr/stats",
		tp.Access():                               "nvr/access",
		tp.Object("front_door", "person"):         "nvr/front_door/person",
		tp.ObjectActive("front_door", "car"):      "nvr/front_door/car/active",
		tp.ObjectSnapshot("front_door", "person"): "nvr/front_door/person/snapshot",
		tp.AudioType("front_door", "gunshot"):     "nvr/front_door/audio/gunshot",
		tp.AudioDBFS("front_door"):                "nvr/front_door/audio/dBFS",
		tp.Status("front_door", "detect"):         "nvr/front_door/status/detect",
		tp.ToggleState("front_door", "detect"):    "nvr/front_door/detect/state",
		tp.ToggleSet("front_door", "detect"):      "nvr/front_door/detect/set",
		tp.PTZ("front_door"):                      "nvr/front_door/ptz",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("topic = %q, want %q", got, want)
		}
	}
}

func TestTopicsPrefixNormalized(t *testing.T) {
	if got := NewTopics("/nvr/").Available(); got != "nvr/available" {
		t.Errorf("Available() = %q", got)
	}
	if got := NewTopics("").Available(); got != "nvr/available" {
		t.Errorf("пустой префикс = %q, want nvr/available", got)
	}
}
