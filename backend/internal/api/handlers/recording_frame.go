package handlers

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nvr/backend/internal/service"
)

// Frame — кадр записи на заданный момент: для превью на шкале архива.
// GET /api/v1/recordings/frame?path=<путь>&t=<секунды от начала файла>&jwt=…
//
// Зачем отдельный маршрут, а не кадр из плеера. Превью нужно до того, как
// запись открыта: оператор ведёт мышью по шкале и хочет видеть, что было
// в этом месте, не запуская воспроизведение. Плеер клиента за это время
// пришлось бы пересоздавать на каждое движение мыши.
//
// Ответ маленький (JPEG шириной 320), поэтому дорогой частью остаётся
// только сам кадр: файл записи берётся из локального кэша, а вырезанный
// кадр — из кэша кадров (см. ниже).
func (h *RecordingHandler) Frame(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	path := q.Get("path")
	if path == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "path is required"})
		return
	}
	t, err := strconv.ParseFloat(q.Get("t"), 64)
	if err != nil || t < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid time"})
		return
	}

	if h.guard.User(r) == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "требуется авторизация"})
		return
	}

	// Доступ — по камере записи: путь в запросе ничего не доказывает.
	var fileCameraID *uuid.UUID
	if err := h.db.QueryRow(r.Context(),
		`SELECT camera_id FROM recordings WHERE file_path = $1 LIMIT 1`, path).Scan(&fileCameraID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "recording file not found"})
		return
	}
	if fileCameraID == nil || !h.guard.Allows(r, *fileCameraID) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "recording file not found"})
		return
	}

	frame, err := h.frameAt(r.Context(), path, t)
	if err != nil {
		switch {
		case errors.Is(err, errRecordingNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "recording file not found"})
		case errors.Is(err, errFrameUnavailable):
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "frame unavailable"})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "frame failed"})
		}
		return
	}

	w.Header().Set("Content-Type", "image/jpeg")
	// Кадр одного момента не меняется: пусть браузер (и QML-картинка)
	// держат его у себя и не спрашивают заново.
	w.Header().Set("Cache-Control", "private, max-age=600")
	w.Header().Set("Content-Length", strconv.Itoa(len(frame)))
	w.Write(frame)
}

var errFrameUnavailable = errors.New("frame unavailable")

// frameStep — шаг, с которым считаются моменты кадра.
//
// Мышью по шкале суток оператор попадает в секунду, реже — точнее: на
// сутках пиксель это две минуты. Округлять до секунды значит попадать
// в кэш при каждом движении, а не запускать ffmpeg заново.
const frameStep = 1.0

// frameCache — кэш вырезанных кадров и локальных копий записей.
//
// Две части. Первая — сами кадры (JPEG по 15–40 КБ): их немного, и они
// маленькие, поэтому живут в памяти. Вторая — копии файлов записей: файл
// записи это десятки мегабайт, и качать его из хранилища на каждое
// движение мыши нельзя, поэтому копия остаётся на диске до вытеснения.
type frameCache struct {
	mu sync.Mutex

	frames     map[string][]byte
	frameOrder []string
	frameLimit int

	files     map[string]string // ключ хранения → локальная копия
	fileOrder []string
	fileLimit int64
	fileSize  int64
	dir       string
}

func newFrameCache() *frameCache {
	dir := filepath.Join(os.TempDir(), "nvr-frame-cache")
	_ = os.MkdirAll(dir, 0o755)
	return &frameCache{
		frames:     make(map[string][]byte),
		frameLimit: 240,
		files:      make(map[string]string),
		// Четыреста мегабайт: примерно десяток записей по пять минут.
		// Больше держать смысла нет — оператор всё равно смотрит
		// одну-две записи подряд.
		fileLimit: 400 << 20,
		dir:       dir,
	}
}

// cachedFrame возвращает кадр из кэша, если он там есть.
func (c *frameCache) cachedFrame(key string) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, ok := c.frames[key]
	return data, ok
}

// storeFrame кладёт кадр в кэш, вытесняя самые старые.
func (c *frameCache) storeFrame(key string, data []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.frames[key]; !exists {
		c.frameOrder = append(c.frameOrder, key)
	}
	c.frames[key] = data
	for len(c.frameOrder) > c.frameLimit {
		oldest := c.frameOrder[0]
		c.frameOrder = c.frameOrder[1:]
		delete(c.frames, oldest)
	}
}

// localFile возвращает локальную копию записи, скачивая её при первом
// обращении. Возвращает путь к файлу.
func (c *frameCache) localFile(key string, download func(dst string) error) (string, error) {
	c.mu.Lock()
	if path, ok := c.files[key]; ok {
		c.mu.Unlock()
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
		// Файл вытеснили или убрали из /tmp — качаем заново.
		c.mu.Lock()
		delete(c.files, key)
		c.mu.Unlock()
		return c.localFile(key, download)
	}
	c.mu.Unlock()

	name := filepath.Join(c.dir, hashKey(key)+".mp4")
	tmp := name + ".part"
	if err := download(tmp); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, name); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}

	info, err := os.Stat(name)
	if err != nil {
		return "", err
	}

	c.mu.Lock()
	c.files[key] = name
	c.fileOrder = append(c.fileOrder, key)
	c.fileSize += info.Size()
	for c.fileSize > c.fileLimit && len(c.fileOrder) > 1 {
		oldest := c.fileOrder[0]
		c.fileOrder = c.fileOrder[1:]
		if path, ok := c.files[oldest]; ok {
			delete(c.files, oldest)
			if st, statErr := os.Stat(path); statErr == nil {
				c.fileSize -= st.Size()
			}
			_ = os.Remove(path)
		}
	}
	c.mu.Unlock()

	return name, nil
}

func hashKey(key string) string {
	sum := sha1.Sum([]byte(key))
	return hex.EncodeToString(sum[:])
}

// frameCacheInstance — один кэш на процесс: файлы записей и кадры общие
// для всех запросов превью.
var frameCacheInstance = newFrameCache()

// frameAt вырезает кадр записи на момент t (секунды от начала файла).
func (h *RecordingHandler) frameAt(ctx context.Context, path string, t float64) ([]byte, error) {
	// Округляем момент: мышь по шкале суток всё равно не даёт точности
	// выше секунды, зато повторные запросы попадают в кэш.
	quantized := float64(int(t/frameStep)) * frameStep
	cacheKey := fmt.Sprintf("%s#%.0f", path, quantized)
	if data, ok := frameCacheInstance.cachedFrame(cacheKey); ok {
		return data, nil
	}

	full, err := h.frameSourceFile(ctx, path)
	if err != nil {
		return nil, err
	}

	data, err := extractFrame(ctx, full, quantized)
	if err != nil {
		return nil, err
	}
	frameCacheInstance.storeFrame(cacheKey, data)
	return data, nil
}

// frameSourceFile — локальный файл записи: своя копия или кэш хранилища.
func (h *RecordingHandler) frameSourceFile(ctx context.Context, path string) (string, error) {
	if strings.HasPrefix(path, "local:") {
		full, err := service.LocalRecordingPath(path)
		if err != nil {
			return "", errRecordingBadPath
		}
		if _, err := os.Stat(full); err != nil {
			return "", errRecordingNotFound
		}
		return full, nil
	}
	if h.videoRepo == nil {
		return "", errStorageUnavailable
	}

	key := strings.TrimPrefix(path, "minio:")
	return frameCacheInstance.localFile(key, func(dst string) error {
		obj, err := h.videoRepo.OpenRange(ctx, key, 0)
		if err != nil {
			return errRecordingNotFound
		}
		defer obj.Close()

		file, err := os.Create(dst)
		if err != nil {
			return err
		}
		if _, err := file.ReadFrom(obj); err != nil {
			file.Close()
			return err
		}
		return file.Close()
	})
}

// extractFrame запускает ffmpeg за одним кадром.
//
// На выходе JPEG шириной 320 — превью показывается в подсказке рядом
// с курсором, и больше ему не нужно: оно и грузится быстрее, и в память
// кэша влезает сотнями.
func extractFrame(ctx context.Context, file string, seconds float64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-ss", fmt.Sprintf("%.3f", seconds),
		"-i", file,
		"-frames:v", "1",
		"-vf", "scale=320:-2",
		"-q:v", "5",
		"-f", "mjpeg",
		"pipe:1",
	)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		// Кадр за пределами записи или битый файл — это не сбой сервера:
		// превью просто не будет, шкала работает и без него.
		return nil, errFrameUnavailable
	}
	return out, nil
}
