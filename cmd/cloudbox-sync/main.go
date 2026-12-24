// cloudbox-sync — двусторонняя синхронизация локальной папки с CloudBox (Windows, Linux, macOS).
//
//	cloudbox-sync -server https://cloud.example.ru -user andrey -local ~/CloudBox -remote /Документы -watch 30s
//
// Пароль — пароль приложения из настроек CloudBox: флаг -password или переменная CLOUDBOX_PASSWORD.
// Правила синхронизации — в internal/syncclient. Графическая версия — cmd/cloudbox-desktop.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/andrk774/cloudbox/internal/syncclient"
)

func main() {
	server := flag.String("server", os.Getenv("CLOUDBOX_SERVER"), "адрес CloudBox, например https://cloud.example.ru")
	user := flag.String("user", os.Getenv("CLOUDBOX_USER"), "имя пользователя")
	pass := flag.String("password", "", "пароль приложения (лучше через CLOUDBOX_PASSWORD)")
	local := flag.String("local", "", "локальная папка")
	remote := flag.String("remote", "/", "папка на сервере, например /Документы")
	watch := flag.Duration("watch", 0, "повторять синхронизацию с этим интервалом (например 30s); 0 — один раз")
	dry := flag.Bool("dry-run", false, "только показать, что будет сделано")
	approval := flag.String("approve-deletions", "", "подтвердить конкретный план массового удаления по токену из ошибки; только один проход")
	mango := flag.Bool("mango-id", false, "войти через системный браузер с Mango ID")
	projects := flag.Bool("projects", false, "выделить папки проектов Mango для этого профиля и включить синхронизацию каждые 30 секунд")
	flag.Parse()
	if *projects {
		if *dry {
			log.Fatal("Для проверки без создания папок укажите -mango-id, -local и -remote вместо -projects")
		}
		*mango = true
		if *local == "" {
			*local = "~/Mango Ecosystem"
		}
		if *remote == "/" {
			*remote = "/Mango Ecosystem"
		}
		if *watch == 0 {
			*watch = 30 * time.Second
		}
	}
	if *approval != "" && *watch != 0 {
		log.Fatal("подтверждение удалений допустимо только без -watch")
	}
	if *mango {
		if *server == "" || *local == "" || *pass != "" {
			log.Fatal("укажите -server и -local без пароля")
		}
		name, token, profile, err := syncclient.BrowserLogin(context.Background(), *server, func(target string) error {
			fmt.Println("Завершите вход в браузере. Адрес для этого компьютера:", target)
			var cmd *exec.Cmd
			switch runtime.GOOS {
			case "windows":
				cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
			case "darwin":
				cmd = exec.Command("open", target)
			default:
				cmd = exec.Command("xdg-open", target)
			}
			if cmd.Start() == nil {
				go cmd.Wait()
			}
			return nil
		})
		if err != nil {
			log.Fatal(err)
		}
		if *user != "" && *user != name {
			log.Fatal("В браузере выбран другой профиль")
		}
		*user, *pass = name, token
		if *projects {
			*local, err = syncclient.ProjectRoot(*local, *server, profile)
			if err != nil {
				log.Fatal(err)
			}
			log.Printf("Папка Mango для %s: %s", name, *local)
		}
	} else if *pass == "" {
		*pass = os.Getenv("CLOUDBOX_PASSWORD")
	}
	if *server == "" || *user == "" || *pass == "" || *local == "" {
		flag.Usage()
		os.Exit(2)
	}
	s, err := syncclient.New(syncclient.Config{Server: *server, User: *user, Password: *pass, MangoID: *mango, Local: *local, Remote: *remote, DryRun: *dry, DeleteApproval: *approval}, log.Printf)
	if err != nil {
		log.Fatal(err)
	}

	dirty := make(chan struct{}, 1)
	if *watch > 0 && !*dry {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go syncclient.Watch(ctx, syncclient.ExpandHome(*local), func() {
			select {
			case dirty <- struct{}{}:
			default:
			}
		}, func(err error) {
			log.Printf("Наблюдение за папкой недоступно. Остаётся проверка по таймеру. %v", err)
		})
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	for {
		start := time.Now()
		if st, err := s.Run(); err != nil {
			log.Printf("ошибка синхронизации: %v", err)
			if *watch == 0 {
				os.Exit(1)
			}
		} else if st.Changed() {
			log.Printf("готово за %s: загружено %d, скачано %d, удалено локально %d, на сервере %d, конфликтов %d",
				time.Since(start).Round(time.Millisecond), st.Up, st.Down, st.DelLocal, st.DelRemote, st.Conflicts)
		}
		if *watch == 0 {
			return
		}
		select {
		case <-stop:
			return
		case <-dirty:
		case <-time.After(*watch):
		}
	}
}
