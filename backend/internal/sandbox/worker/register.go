package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

func Register(ctx context.Context, client *http.Client, managerURL string, status protocol.WorkerStatus) error {
	body, err := json.Marshal(status)
	if err != nil {
		return err
	}
	url := strings.TrimRight(managerURL, "/") + "/internal/v1/workers/register"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("worker 注册失败: HTTP %d", res.StatusCode)
	}
	return nil
}
