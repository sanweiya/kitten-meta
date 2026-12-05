package tray

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildPixmapsStates(t *testing.T) {
	for _, state := range []string{"running", "starting", "stopping", "error", "stopped"} {
		pixmaps := BuildPixmaps(state)
		if len(pixmaps) != 3 {
			t.Fatalf("state %s: len(pixmaps) = %d, want 3", state, len(pixmaps))
		}
		for _, pm := range pixmaps {
			wantBytes := int(pm.Width) * int(pm.Height) * 4
			if len(pm.Data) != wantBytes {
				t.Fatalf("state %s %dx%d: len(Data)=%d want %d", state, pm.Width, pm.Height, len(pm.Data), wantBytes)
			}
			opaque := 0
			for i := 0; i < len(pm.Data); i += 4 {
				if pm.Data[i] > 128 {
					opaque++
				}
			}
			if opaque < wantBytes/16 {
				t.Fatalf("state %s %dx%d: too few opaque pixels (%d)", state, pm.Width, pm.Height, opaque)
			}
		}
	}
}

func TestIconSVGMatchesAsset(t *testing.T) {
	assetPath := filepath.Join("..", "..", "assets", "kitten-meta.svg")
	raw, err := os.ReadFile(assetPath)
	if err != nil {
		t.Fatalf("read %s: %v", assetPath, err)
	}
	// Embedded iconSVG should contain the same squircle frame and cat geometry as assets/kitten-meta.svg.
	if !strings.Contains(iconSVG, `rx="13"`) || !strings.Contains(string(raw), `rx="13"`) {
		t.Fatal("iconSVG and asset missing rounded-rectangle desktop frame")
	}
	if !strings.Contains(iconSVG, "M 22.0 2.8") || !strings.Contains(string(raw), "M 22.0 2.8") {
		t.Fatal("iconSVG and asset missing outer cat silhouette")
	}
	if !strings.Contains(iconSVG, "M 37.4 46.2") || !strings.Contains(string(raw), "M 37.4 46.2") {
		t.Fatal("iconSVG and asset missing collar diamond charm")
	}
}

func TestEnsureIconWritesAssets(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	EnsureIcon()

	svgPath := filepath.Join(dir, "icons", "hicolor", "scalable", "apps", "kitten-meta.svg")
	if _, err := os.Stat(svgPath); err != nil {
		t.Fatalf("missing svg icon: %v", err)
	}
	for _, size := range []string{"32x32", "64x64", "128x128"} {
		pngPath := filepath.Join(dir, "icons", "hicolor", size, "apps", "kitten-meta.png")
		f, err := os.Open(pngPath)
		if err != nil {
			t.Fatalf("missing png icon %s: %v", size, err)
		}
		img, err := png.Decode(f)
		_ = f.Close()
		if err != nil {
			t.Fatalf("decode %s: %v", size, err)
		}
		if img.Bounds().Dx() == 0 || img.Bounds().Dy() == 0 {
			t.Fatalf("empty decoded image for %s", size)
		}
	}
	png128 := filepath.Join(dir, "icons", "hicolor", "128x128", "apps", "kitten-meta.png")
	before, err := os.Stat(png128)
	if err != nil {
		t.Fatal(err)
	}
	EnsureIcon()
	after, err := os.Stat(png128)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("EnsureIcon rewrote existing PNGs unnecessarily")
	}
}
