package config

import (
	"strings"
	"testing"
)

// Сценарии stand-profiles (chat-images): поле профиля images.

func TestProfileImagesFalse(t *testing.T) {
	g, r := writeLayers(t, glmProfile+"    images: false\n", "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if im := cfg.Profiles["glm"].Images; im == nil || *im {
		t.Fatalf("images %v, want false", im)
	}
	if cfg.Profiles["glm"].Images == nil {
		t.Fatal("unset")
	}
}

func TestProfileImagesUnset(t *testing.T) {
	g, r := writeLayers(t, glmProfile, "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Profiles["glm"].Images != nil {
		t.Fatal("images must stay unset")
	}
}

func TestProfileImagesInvalid(t *testing.T) {
	g, r := writeLayers(t, "profiles:\n  basalt:\n    kind: local_stand\n    base_url: http://127.0.0.1:8004\n    images: maybe\n", "")
	_, err := Load(g, r)
	if err == nil || !strings.Contains(err.Error(), "basalt") || !strings.Contains(err.Error(), "images") {
		t.Fatalf("error %v", err)
	}
}
