package main

import (
	"fmt"
	"log"
	"os"

	sms "github.com/pmoncadaisla/huawei-flybox-sms-api"
	"github.com/pmoncadaisla/huawei-flybox-sms-api/internal/httpapi"
	"github.com/pmoncadaisla/huawei-flybox-sms-api/internal/huawei"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-v") {
		fmt.Println(version)
		return
	}

	baseURL := getenv("ROUTER_BASE_URL", "http://192.168.10.1")
	username := getenv("ROUTER_USERNAME", "admin")
	password := os.Getenv("ROUTER_PASSWORD")
	if password == "" {
		log.Fatal("ROUTER_PASSWORD environment variable is required")
	}
	listenAddr := getenv("LISTEN_ADDR", ":8080")

	// The OpenAPI spec is embedded in the binary; OPENAPI_SPEC_PATH allows
	// overriding it with a file on disk.
	spec := sms.OpenAPISpec
	if specPath := os.Getenv("OPENAPI_SPEC_PATH"); specPath != "" {
		data, err := os.ReadFile(specPath)
		if err != nil {
			log.Fatalf("reading OPENAPI_SPEC_PATH: %v", err)
		}
		spec = data
	}

	client := huawei.New(baseURL, username, password)
	router := httpapi.NewRouter(client, spec)

	log.Printf("smsapi %s listening on %s (router %s)", version, listenAddr, baseURL)
	if err := router.Run(listenAddr); err != nil {
		log.Fatal(err)
	}
}
