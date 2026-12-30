// dvrprobe — проверка связи с видеорегистратором из командной строки.
//
// Нужна, чтобы разбираться с устройством до того, как оно заведено в
// интерфейсе: печатает сведения, состояние каналов, диски и записи за
// указанное число суток.
//
// Запуск:
//
//	go run ./cmd/dvrprobe -host 192.168.1.198 -user admin1 -pass 96811621q
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/nvr/backend/internal/dvr"
)

func main() {
	host := flag.String("host", "", "адрес регистратора")
	port := flag.Int("port", 0, "порт протокола (по умолчанию — по производителю)")
	vendor := flag.String("vendor", dvr.VendorXiongmai, "производитель")
	user := flag.String("user", "admin", "имя пользователя")
	pass := flag.String("pass", "", "пароль")
	days := flag.Int("days", 1, "за сколько суток показать записи")
	flag.Parse()

	if *host == "" {
		fmt.Fprintln(os.Stderr, "нужен -host")
		os.Exit(2)
	}

	client, err := dvr.Open(dvr.Config{
		Vendor: *vendor, Host: *host, Port: *port,
		Username: *user, Password: *pass, Timeout: 15 * time.Second,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "подключение:", err)
		os.Exit(1)
	}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	info, err := client.Info(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "сведения:", err)
	} else {
		fmt.Printf("устройство: %s %s, прошивка %s, серийник %s, каналов %d, часы %s\n",
			info.Vendor, info.Model, info.Firmware, info.Serial, info.Channels,
			info.Time.Format("2006-01-02 15:04:05"))
	}

	channels, err := client.Channels(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "каналы:", err)
	} else {
		fmt.Printf("каналов в состоянии: %d\n", len(channels))
		for _, ch := range channels {
			if !ch.Online && ch.Bitrate == 0 {
				continue
			}
			fmt.Printf("  канал %d: %d кбит/с, запись %v\n", ch.Number, ch.Bitrate, ch.Recording)
		}
	}

	disks, err := client.Disks(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "диски:", err)
	} else if len(disks) == 0 {
		fmt.Println("дисков нет")
	} else {
		for _, d := range disks {
			fmt.Printf("  диск %d: %.1f ГБ, свободно %.1f ГБ\n",
				d.Number, float64(d.SizeMB)/1024, float64(d.FreeMB)/1024)
		}
	}

	to := time.Now()
	from := to.AddDate(0, 0, -*days)
	for _, ch := range channels {
		if !ch.Online && ch.Bitrate == 0 {
			continue
		}
		files, err := client.Files(ctx, ch.Number, from, to)
		if err != nil {
			fmt.Fprintf(os.Stderr, "записи канала %d: %v\n", ch.Number, err)
			continue
		}
		fmt.Printf("канал %d: записей %d\n", ch.Number, len(files))
		for i, f := range files {
			if i >= 5 {
				break
			}
			fmt.Printf("  %s: %s — %s, %.1f МБ\n", f.Name,
				f.Start.Format("2006-01-02 15:04:05"),
				f.End.Format("2006-01-02 15:04:05"),
				float64(f.Size)/1048576)
		}
	}
}
