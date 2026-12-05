package llm

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func encodeTestJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := 0; x < width; x += 8 {
		for y := 0; y < height; y += 8 {
			img.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 120, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("не удалось закодировать тестовый кадр: %v", err)
	}
	return buf.Bytes()
}

// Кадр камеры (1920×1080) уменьшается: зрячая модель иначе режет картинку
// на шесть плиток и считает их десятками секунд на процессоре.
func TestShrinkForCaptionDownscales(t *testing.T) {
	src := encodeTestJPEG(t, 1920, 1080)
	out := shrinkForCaption(src)

	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("результат не разбирается как JPEG: %v", err)
	}
	if w := img.Bounds().Dx(); w > maxCaptionSide {
		t.Errorf("ширина после уменьшения: %d, предел %d", w, maxCaptionSide)
	}
	// Пропорции должны сохраниться: искажённый кадр модель опишет неверно.
	// Размер считаем от предела, а не числом: предел подбирается по
	// качеству описаний, и тест не должен падать от его изменения.
	wantW := maxCaptionSide
	wantH := maxCaptionSide * 9 / 16
	if w, h := img.Bounds().Dx(), img.Bounds().Dy(); w != wantW || h != wantH {
		t.Errorf("получено %dx%d, ожидалось %dx%d", w, h, wantW, wantH)
	}
}

// Небольшой кадр не трогаем: лишняя перекодировка только ухудшает картинку.
func TestShrinkForCaptionKeepsSmall(t *testing.T) {
	src := encodeTestJPEG(t, 640, 360)
	if out := shrinkForCaption(src); !bytes.Equal(out, src) {
		t.Error("кадр меньше предела был перекодирован")
	}
}

// Порченые данные не должны ломать подпись: отправляем как есть, пусть
// модель решает сама.
func TestShrinkForCaptionKeepsBrokenData(t *testing.T) {
	src := []byte("не jpeg")
	if out := shrinkForCaption(src); !bytes.Equal(out, src) {
		t.Error("некорректные данные были изменены")
	}
}
