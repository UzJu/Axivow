package gateway_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestGatewayBinaryHasNoDatabaseDriver(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/UzJu/Axivow/backend/cmd/axivow-gateway").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	if strings.Contains(string(out), "github.com/jackc/pgx") {
		t.Fatal("gateway 数据面不得依赖 pgx；落库必须走 Backend ingest API")
	}
}
