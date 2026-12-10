package photos

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func TestValidateImageBusyWhenDecodeInFlight(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.Black)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	decodeSem <- struct{}{}
	defer func() { <-decodeSem }()
	if _, err := validateImage(buf.Bytes(), "image/jpeg"); !errors.Is(err, ErrImageBusy) {
		t.Fatalf("err = %v, want ErrImageBusy", err)
	}
}

func TestValidateImageRejectsOverPixelCap(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 3000, 2000)) // 6 MP > 4 MP cap, never decoded
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := validateImage(buf.Bytes(), "image/jpeg"); !errors.Is(err, errInvalidImage) {
		t.Fatalf("err = %v, want errInvalidImage", err)
	}
}
