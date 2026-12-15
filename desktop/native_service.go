package main

import (
	"encoding/json"
	"net/http"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type ConnectionInfo struct {
	IsDesktop  bool   `json:"is_desktop"`
	BaseURL    string `json:"base_url"`
	MCPURL     string `json:"mcp_url"`
	AdminToken string `json:"admin_token"`
	DataDir    string `json:"data_dir"`
}

// NativeService exposes local OS capabilities to the Wails v3 frontend.
type NativeService struct {
	mu   sync.RWMutex
	app  *application.App
	info ConnectionInfo
}

func NewNativeService(info ConnectionInfo) *NativeService {
	return &NativeService{info: info}
}

func (n *NativeService) SetApp(app *application.App) {
	n.app = app
}

func (n *NativeService) GetConnectionInfo() ConnectionInfo {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.info
}

func (n *NativeService) UpdateMCPURL(mcpURL string) {
	n.mu.Lock()
	n.info.MCPURL = mcpURL
	n.mu.Unlock()
}

func (n *NativeService) PickDirectory(title string) (string, error) {
	if n.app == nil {
		return "", nil
	}
	if title == "" {
		title = "Select Workspace Directory"
	}
	dialog := n.app.Dialog.OpenFile().
		SetTitle(title).
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true)
	return dialog.PromptForSingleSelection()
}

// DesktopBridgeMiddleware serves desktop connection metadata and native dialog helpers
// directly from the Wails v3 AssetServer so the React frontend requires zero manual setup.
func DesktopBridgeMiddleware(svc *NativeService) application.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/arbor-desktop-config.json":
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				_ = json.NewEncoder(w).Encode(svc.GetConnectionInfo())
				return
			case "/arbor-desktop/pick-directory":
				if r.Method != http.MethodPost {
					http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
					return
				}
				var req struct {
					Title string `json:"title"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				dir, err := svc.PickDirectory(req.Title)
				w.Header().Set("Content-Type", "application/json")
				if err != nil {
					w.WriteHeader(http.StatusInternalServerError)
					_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]string{"path": dir})
				return
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}
