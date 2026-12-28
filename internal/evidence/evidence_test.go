package evidence

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"testing"

	"tennisconnect/internal/testutil"
)

func TestValidateEvidenceImageAcceptsAndReencodesSupportedFormats(t *testing.T) {
	webpData, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, mediaType string
		data            []byte
		width, height   int
	}{
		{name: "JPEG", mediaType: "image/jpeg", data: testutil.PhotoJPEG(t, 4, 3), width: 4, height: 3},
		{name: "PNG", mediaType: "image/png", data: testutil.PhotoPNG(t, 4, 3), width: 4, height: 3},
		{name: "WebP", mediaType: "image/webp", data: webpData, width: 1, height: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := ValidateEvidenceImage(test.data, test.mediaType)
			if err != nil {
				t.Fatal(err)
			}
			config, format, err := image.DecodeConfig(bytes.NewReader(got))
			if err != nil || format != "jpeg" || config.Width != test.width || config.Height != test.height {
				t.Fatalf("validated = %s %dx%d, err=%v", format, config.Width, config.Height, err)
			}
		})
	}
}

func TestValidateEvidenceImageAppliesLimitsAndRejectsInvalidInputs(t *testing.T) {
	got, err := ValidateEvidenceImage(testutil.PhotoPNG(t, 2000, 1000), "image/png")
	if err != nil {
		t.Fatal(err)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(got))
	if err != nil || config.Width != 1600 || config.Height != 800 {
		t.Fatalf("resized dimensions = %dx%d, err=%v", config.Width, config.Height, err)
	}
	oversized := append(testutil.PhotoJPEG(t, 4, 3), make([]byte, MaxEvidenceBytes+1)...)
	for name, input := range map[string]struct {
		data []byte
		kind string
	}{
		"mismatch":  {testutil.PhotoJPEG(t, 4, 3), "image/png"},
		"oversize":  {oversized, "image/jpeg"},
		"pixel cap": {testutil.PhotoPNG(t, 5000, 4001), "image/png"},
		"malformed": {[]byte("not an image"), "image/jpeg"},
		"empty":     {nil, "image/jpeg"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ValidateEvidenceImage(input.data, input.kind); err == nil {
				t.Fatal("accepted invalid evidence image")
			}
		})
	}
}

func TestValidateEvidenceImageStripsEXIFAndAppliesOrientation(t *testing.T) {
	got, err := ValidateEvidenceImage(testutil.PhotoJPEGWithEXIF(t), "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(got, []byte("Exif")) || bytes.Contains(got, []byte("private-exif-marker")) {
		t.Fatal("evidence output retained EXIF")
	}
	got, err = ValidateEvidenceImage(testutil.PhotoJPEGWithOrientation(t, 6), "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(got))
	if err != nil || decoded.Bounds().Dx() != 30 || decoded.Bounds().Dy() != 20 {
		t.Fatalf("rotated evidence = %v, err=%v", decoded.Bounds(), err)
	}
	points := [4]image.Point{{X: 2, Y: 2}, {X: 27, Y: 2}, {X: 2, Y: 17}, {X: 27, Y: 17}}
	wantColors := [4]color.RGBA{{B: 255, A: 255}, {R: 255, A: 255}, {R: 255, G: 255, B: 255, A: 255}, {G: 255, A: 255}}
	for i, point := range points {
		r, g, b, _ := decoded.At(point.X, point.Y).RGBA()
		got := [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
		want := [3]int{int(wantColors[i].R), int(wantColors[i].G), int(wantColors[i].B)}
		for channel := range got {
			difference := got[channel] - want[channel]
			if difference < 0 {
				difference = -difference
			}
			if difference > 32 {
				t.Fatalf("orientation color at %v = %v, want %v within 32 JPEG error", point, got, want)
			}
		}
	}
}

func TestValidateEvidenceImageBusyWhenDecodeInFlight(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.Black)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	decodeSem <- struct{}{}
	defer func() { <-decodeSem }()
	if _, err := ValidateEvidenceImage(buf.Bytes(), "image/jpeg"); !errors.Is(err, ErrImageBusy) {
		t.Fatalf("err = %v, want ErrImageBusy", err)
	}
}
