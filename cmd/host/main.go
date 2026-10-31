package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"tether/internal/netutil"
	"tether/internal/platform"
	"tether/internal/process"
	"tether/internal/signaling"
)

//go:embed web/*
var webFiles embed.FS

const port = "8787"

// version é injetada no build de release:
//
//	go build -ldflags "-X main.version=1.2.0" ./cmd/host
var version = "dev"

func main() {
	if err := process.BoostCurrent(); err != nil {
		log.Printf("[host] aviso: não foi possível elevar prioridade: %v", err)
	} else {
		log.Println("[host] prioridade alta ativa")
	}

	hostName, _ := os.Hostname()
	srv := signaling.NewServer(hostName, version)

	webFS, err := fs.Sub(webFiles, "web")
	if err != nil {
		log.Fatal(err)
	}

	ip := netutil.LANAddress()
	srv.SetLANAddress(ip)

	httpSrv := &http.Server{
		Addr:    ":" + port,
		Handler: srv.Routes(cacheControl(http.FileServer(http.FS(webFS)))),
		// Sem ReadHeaderTimeout um cliente que abre a conexão e nunca termina
		// o cabeçalho segura uma goroutine para sempre (Slowloris). Não há
		// WriteTimeout de propósito: o teste de banda e o WebSocket de
		// signaling são respostas longas legítimas.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
	}

	printBanner(ip)
	go func() {
		time.Sleep(400 * time.Millisecond)
		if err := platform.OpenURL("http://localhost:" + port + "/host.html"); err != nil {
			log.Printf("[host] não foi possível abrir o navegador: %v", err)
		}
	}()

	// Ctrl+C (ou fechar o console, que o Go entrega como SIGTERM) encerra a
	// sessão ativa antes de sair: solta o controle virtual do
	// ViGEm (senão o Windows fica com um Xbox 360 "plugado") e mata os FFmpeg.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		log.Println("[host] encerrando...")
		srv.Shutdown()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()

	if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func printBanner(ip string) {
	fmt.Println("╔══════════════════════════════════════════╗")
	fmt.Printf("║          TETHER  ·  host  %-15s ║\n", version)
	fmt.Println("╠══════════════════════════════════════════╣")
	fmt.Printf("║  Painel host : http://localhost:%s        \n", port)
	fmt.Printf("║  Client LAN  : http://%s:%s/client.html\n", ip, port)
	fmt.Println("╚══════════════════════════════════════════╝")
}
