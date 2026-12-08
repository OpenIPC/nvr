package service

import (
	"os"
	"path/filepath"
	"testing"
)

// TestArchiveRoot проверяет выбор каталога для оценки свободного места.
//
// Оценка идёт по ближайшему существующему каталогу: папка архива может быть
// ещё не создана (первый запуск, смена пути), но раздел, на который она
// ляжет, уже существует и именно его заполнение важно.
func TestArchiveRoot(t *testing.T) {
	if got := archiveRoot(""); got != "/" {
		t.Fatalf("пустой путь должен давать корень, получено %q", got)
	}

	dir := t.TempDir()
	nested := filepath.Join(dir, "recordings", "2026", "12")
	if got := archiveRoot(nested); got != dir {
		t.Fatalf("для несуществующего пути ожидался ближайший предок %q, получено %q", dir, got)
	}

	if got := archiveRoot(dir); got != dir {
		t.Fatalf("существующий каталог должен возвращаться как есть, получено %q", got)
	}
}

// TestDiskUsage проверяет, что занятость раздела считается и укладывается
// в проценты.
func TestDiskUsage(t *testing.T) {
	dir := t.TempDir()
	used, total, free, ok := diskUsage(dir)
	if !ok {
		t.Fatal("не удалось прочитать занятость раздела")
	}
	if total <= 0 || free < 0 {
		t.Fatalf("неверные объёмы: total=%d free=%d", total, free)
	}
	if used < 0 || used > 100 {
		t.Fatalf("занятость вне диапазона 0..100: %f", used)
	}

	// Удалённый каталог — не повод падать: возвращаем признак неудачи,
	// а очистка просто не выполнится.
	gone := filepath.Join(os.TempDir(), "nvr-no-such-dir-for-test")
	if _, _, _, ok := diskUsage(gone); ok {
		t.Fatal("для отсутствующего пути ожидался отказ")
	}
}
