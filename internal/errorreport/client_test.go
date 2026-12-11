package errorreport

import "testing"

func TestClientMetadata(t *testing.T) {
	event := Envelope{Source: "android", Event: Event{Type: "StateError", Component: "android", Frames: []string{"package:cloudbox/screens/files.dart:3:4"}}}
	if !ValidClient(event) {
		t.Fatal("valid app frame rejected")
	}
	event.Event.Frames = []string{"https://example.test/?token=secret"}
	if ValidClient(event) {
		t.Fatal("private URL accepted")
	}
	event.Event.Frames = nil
	event.Event.Type = "Error: secret"
	if ValidClient(event) {
		t.Fatal("exception message accepted")
	}
	event.Event.Type = "Error"
	event.Source = "worker"
	if ValidClient(event) {
		t.Fatal("client impersonated worker")
	}
}
