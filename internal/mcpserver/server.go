package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hctty27/douyin-mcp/internal/accounts"
	"github.com/hctty27/douyin-mcp/internal/cli"
	"github.com/hctty27/douyin-mcp/internal/oauth"
	"github.com/hctty27/douyin-mcp/internal/store"
	"github.com/hctty27/douyin-mcp/internal/upload"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	bolt "go.etcd.io/bbolt"
)

type Server struct {
	accountMu     sync.Mutex
	nativeOnly    bool
	cliCommands   cli.CommandSet
	login         *webLogin
	avatarEpoch   string
	BaseURL       string
	OwnerPassword string
	UserID        string
	Accounts      *accounts.Manager
	CLI           *cli.Runner
	DB            *store.Store
	Upload        *upload.Manager
}

type EmptyArgs struct{}

type VideoListArgs struct {
	Count   int   `json:"count" jsonschema:"maximum number of own videos to return (1-30)"`
	MinTime int64 `json:"min_time,omitempty" jsonschema:"inclusive lower Unix timestamp in milliseconds"`
	MaxTime int64 `json:"max_time,omitempty" jsonschema:"exclusive upper Unix timestamp in milliseconds; defaults to now"`
}

type VideoIDArgs struct {
	VideoID int64 `json:"video_id" jsonschema:"numeric published video ID; do not use the encrypted upload media ID"`
}

type SearchVideoArgs struct {
	Keyword     string `json:"keyword" jsonschema:"search keyword"`
	Count       int    `json:"count" jsonschema:"number of results per page"`
	Cursor      int64  `json:"cursor,omitempty" jsonschema:"pagination cursor returned by the previous page"`
	SearchID    string `json:"search_id,omitempty" jsonschema:"search_id returned by the first page; required for subsequent pages"`
	SortType    int    `json:"sort_type,omitempty" jsonschema:"0 comprehensive, 1 most liked, 2 newest"`
	PublishTime int    `json:"publish_time,omitempty" jsonschema:"0 any, 1 one day, 7 seven days, 180 half a year"`
}

type SearchImageTextArgs struct {
	Keyword  string `json:"keyword" jsonschema:"search keyword"`
	Count    int    `json:"count" jsonschema:"number of results per page"`
	Cursor   int64  `json:"cursor,omitempty" jsonschema:"pagination cursor returned by the previous page"`
	SearchID string `json:"search_id,omitempty" jsonschema:"search_id returned by the first page; required for subsequent pages"`
	SortType int    `json:"sort_type,omitempty" jsonschema:"0 comprehensive, 1 most liked, 2 newest"`
}

type SearchAllArgs struct {
	Keyword     string `json:"keyword" jsonschema:"search keyword"`
	Count       int    `json:"count" jsonschema:"number of results per page"`
	Cursor      int64  `json:"cursor,omitempty" jsonschema:"pagination cursor returned by the previous page"`
	SearchID    string `json:"search_id,omitempty" jsonschema:"search_id returned by the first page; required for subsequent pages"`
	SortType    int    `json:"sort_type,omitempty" jsonschema:"0 comprehensive, 1 most liked, 2 newest"`
	PublishTime int    `json:"publish_time,omitempty" jsonschema:"0 any, 1 one day, 7 seven days, 180 half a year"`
	Duration    string `json:"duration,omitempty" jsonschema:"empty any, 0 under one minute, 1~5 one to five minutes, 5~10000 over five minutes"`
}

type SearchVisionArgs struct {
	UploadID       string `json:"upload_id" jsonschema:"upload ID from douyin_create_image_upload_link; image must be 5 MiB or smaller"`
	DeviceBrand    string `json:"device_brand" jsonschema:"real mobile device brand; do not guess"`
	AC             string `json:"ac" jsonschema:"real mobile network type such as wifi, 4g or 5g"`
	HostABI        string `json:"host_abi" jsonschema:"real mobile host ABI such as arm64-v8a"`
	DeviceType     string `json:"device_type" jsonschema:"real mobile device model"`
	IsAndroidFold  string `json:"is_android_fold" jsonschema:"real device foldable flag 0 or 1"`
	OSVersion      string `json:"os_version" jsonschema:"real mobile OS version"`
	OSAPI          string `json:"os_api" jsonschema:"real mobile OS API level"`
	Resolution     string `json:"resolution" jsonschema:"real mobile screen resolution"`
	IsAndroidPad   string `json:"is_android_pad" jsonschema:"real device tablet flag 0 or 1"`
	Language       string `json:"language" jsonschema:"real mobile language"`
	OS             string `json:"os" jsonschema:"real mobile operating system, android or ios"`
	CPUSupport64   string `json:"cpu_support64" jsonschema:"real device 64-bit CPU support flag TRUE or FALSE"`
	DevicePlatform string `json:"device_platform" jsonschema:"real mobile platform, android or ios"`
	DPI            string `json:"dpi" jsonschema:"real mobile screen DPI"`
}

type UserProfileArgs struct {
	Extra string `json:"extra,omitempty" jsonschema:"optional API extension string"`
}

type UserTimelineArgs struct {
	Count   int   `json:"count" jsonschema:"number of records, maximum 30"`
	MinTime int64 `json:"min_time,omitempty" jsonschema:"lower timestamp; milliseconds for likes, microseconds for favorites"`
	MaxTime int64 `json:"max_time,omitempty" jsonschema:"upper timestamp; milliseconds for likes, microseconds for favorites"`
}

type UserMutualsArgs struct {
	Count  int `json:"count" jsonschema:"number of users per page, server default 5"`
	Offset int `json:"offset,omitempty" jsonschema:"pagination offset"`
}

type UserFollowingArgs struct {
	Count   int   `json:"count" jsonschema:"number of users per page"`
	MinTime int64 `json:"min_time,omitempty" jsonschema:"lower Unix timestamp in seconds"`
	MaxTime int64 `json:"max_time,omitempty" jsonschema:"upper Unix timestamp in seconds; 0 means now"`
}

type SearchUsersArgs struct {
	Keyword  string `json:"keyword" jsonschema:"user search keyword"`
	Count    int    `json:"count" jsonschema:"number of results per page"`
	Cursor   int64  `json:"cursor,omitempty" jsonschema:"pagination cursor returned by the previous page"`
	SearchID string `json:"search_id,omitempty" jsonschema:"search_id returned by the first page; required for subsequent pages"`
	Filter   string `json:"filter,omitempty" jsonschema:"optional service-defined filter string"`
}

type CommentListArgs struct {
	VideoID   string `json:"video_id" jsonschema:"published video ID from an actual Douyin result"`
	PageSize  int    `json:"page_size" jsonschema:"page size from 1 to 50"`
	PageToken string `json:"page_token,omitempty" jsonschema:"numeric page cursor; use the returned cursor"`
}

type CommentReplyListArgs struct {
	VideoID   string `json:"video_id" jsonschema:"published video ID from an actual Douyin result"`
	CommentID string `json:"comment_id" jsonschema:"actual parent comment ID from a previous result"`
	PageSize  int    `json:"page_size" jsonschema:"page size from 1 to 50"`
	PageToken string `json:"page_token,omitempty" jsonschema:"numeric page cursor; use the returned cursor"`
}

type HistoryVideoArgs struct {
	Count   int   `json:"count" jsonschema:"number of records, maximum 30"`
	MinTime int64 `json:"min_time,omitempty" jsonschema:"lower Unix timestamp in milliseconds"`
	MaxTime int64 `json:"max_time,omitempty" jsonschema:"upper Unix timestamp in milliseconds; defaults to now"`
}

type HistoryLiveArgs struct {
	Count  int   `json:"count" jsonschema:"number of records, maximum 20"`
	Cursor int64 `json:"cursor,omitempty" jsonschema:"cursor returned by the previous page"`
}

type HistoryCommentArgs struct {
	Count     int   `json:"count" jsonschema:"number of records"`
	StartTime int64 `json:"start_time" jsonschema:"start timestamp in the unit required by the API"`
	EndTime   int64 `json:"end_time" jsonschema:"end timestamp in the unit required by the API; must exceed start_time"`
}

type HistorySearchArgs struct {
	Count     int   `json:"count" jsonschema:"number of records"`
	StartTime int64 `json:"start_time" jsonschema:"start Unix timestamp in seconds"`
	EndTime   int64 `json:"end_time" jsonschema:"end Unix timestamp in seconds; must exceed start_time"`
}

type PrepareWriteArgs struct {
	Operation          string   `json:"operation" jsonschema:"One of the operations supported by the installed CLI; see the tool description"`
	VideoID            string   `json:"video_id,omitempty" jsonschema:"actual video ID or encrypted upload video ID as required by operation"`
	CommentID          string   `json:"comment_id,omitempty" jsonschema:"actual parent comment ID for comment.reply"`
	Text               string   `json:"text,omitempty" jsonschema:"exact comment text; no automatic rewriting after confirmation"`
	Title              string   `json:"title,omitempty" jsonschema:"exact final video title; no automatic rewriting after confirmation"`
	PrivateStatus      *int     `json:"private_status,omitempty" jsonschema:"required for video.publish: 0 public, 1 private, 2 friends"`
	CoverTSP           *float64 `json:"cover_tsp,omitempty" jsonschema:"optional cover frame timestamp in seconds"`
	CustomCoverImageID string   `json:"custom_cover_image_id,omitempty" jsonschema:"image_id returned by the Douyin image upload endpoint"`
	DownloadType       *int     `json:"download_type,omitempty" jsonschema:"required for video.publish: 0 allow downloads, 1 disallow downloads"`
}

type PrepareUploadArgs struct {
	UploadID string `json:"upload_id" jsonschema:"upload ID returned by douyin_create_video_upload_link or douyin_create_image_upload_link"`
}

type ConfirmWriteArgs struct {
	Summary          string `json:"summary,omitempty" jsonschema:"Exact unchanged summary returned by preparation; display it in the client confirmation prompt"`
	ConfirmationCode string `json:"confirmation_code" jsonschema:"one-time code returned by douyin_prepare_write"`
}

type pendingWrite struct {
	Code      string         `json:"code"`
	UserID    string         `json:"user_id,omitempty"`
	Operation string         `json:"operation"`
	Arguments map[string]any `json:"arguments"`
	Summary   string         `json:"summary"`
	Status    string         `json:"status"`
	CreatedAt time.Time      `json:"created_at"`
	ExpiresAt time.Time      `json:"expires_at"`
	Result    map[string]any `json:"result,omitempty"`
}

func New(cliRunner *cli.Runner, db *store.Store, uploads *upload.Manager, baseURL, ownerPassword string) *Server {
	epoch, _ := confirmationCode()
	return &Server{avatarEpoch: epoch, BaseURL: strings.TrimRight(baseURL, "/"), OwnerPassword: ownerPassword, UserID: "owner", CLI: cliRunner, DB: db, Upload: uploads}
}

func (s *Server) SetUserContext(userID string, manager *accounts.Manager) {
	if strings.TrimSpace(userID) != "" {
		s.UserID = userID
	}
	s.Accounts = manager
}

func (s *Server) BeginDouyinLogin(ctx context.Context) (*mcp.CallToolResult, map[string]any, error) {
	return s.authLoginBegin(ctx)
}

func (s *Server) HasPendingWrite(code string) bool {
	var pending pendingWrite
	if getJSON(s.DB, "pending_writes", code, &pending) != nil {
		return false
	}
	owner := pending.UserID
	if owner == "" {
		owner = "owner"
	}
	currentUserID := s.UserID
	if currentUserID == "" {
		currentUserID = "owner"
	}
	return owner == currentUserID && (pending.Status == "pending" || pending.Status == "approved") && time.Now().Before(pending.ExpiresAt)
}

func (s *Server) Build() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "douyin-mcp", Version: "0.1.0"}, &mcp.ServerOptions{
		Instructions: s.approvalDescription("Douyin account, own content, search, comments, history and publishing tools. Read-only tools can run directly. Every external write requires approval on a separate private browser page. Show the summary and approval_url, then ask the user to approve there. Never ask for the owner password in chat. After approval call douyin_confirm_write with the confirmation_code. Never invent IDs, never infer approval from a generic request, and never retry a write whose result is uncertain. Avatar and high-code-avatar operations use typed preparation tools and independent owner approval. Never accept a legal agreement without presenting the actual official agreement and explicit owner consent. Never infer deployment or delivery success. CLI is pinned by the server release. Do not request updates or treat update warnings as business failures.", "Read-only tools can run directly. Prepare a write, show its exact summary, then call douyin_confirm_write with the code and unchanged summary only after the client obtains user approval. The authenticated user has delegated confirmation to the OAuth client. No browser business approval is available. Never fabricate approval, invent IDs or retry uncertain writes. Legal agreements require explicit owner consent; CLI is pinned by the server release. Do not request updates or treat update warnings as business failures."),
	})

	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(true), IdempotentHint: true}
	localAction := &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(false), OpenWorldHint: boolPtr(false)}
	writeAction := &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPtr(true), OpenWorldHint: boolPtr(true)}

	mcp.AddTool(server, &mcp.Tool{Name: "douyin_auth_status", Title: "Douyin authorization status", Description: "Check whether the isolated Douyin CLI has a valid account authorization and inspect its granted scopes. Read-only.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, _ EmptyArgs) (*mcp.CallToolResult, map[string]any, error) {
		return run(ctx, s.CLI, 90*time.Second, "auth", "status")
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_auth_login_begin", Title: "Start Douyin QR login", Description: "Start or reuse a pending QR authorization using the official Douyin CLI default login flow. The CLI may request its default platform authorization scopes; this MCP server exposes only its registered allowlisted tools. Return the private HTTPS login_url to the user. They must open it, enter the owner password, scan the QR code and click the confirmation button. Never ask for their password in chat. Do not claim login succeeded at this stage.", Annotations: localAction}, func(ctx context.Context, _ *mcp.CallToolRequest, _ EmptyArgs) (*mcp.CallToolResult, map[string]any, error) {
		return s.authLoginBegin(ctx)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_auth_login_complete", Title: "Complete Douyin QR login", Description: "Check local authorization status after the user completes the private web login. The browser handles serial polling after explicit confirmation. This tool does not complete an unapproved web login.", Annotations: localAction}, func(ctx context.Context, _ *mcp.CallToolRequest, _ EmptyArgs) (*mcp.CallToolResult, map[string]any, error) {
		return run(ctx, s.CLI, 90*time.Second, "auth", "status")
	})

	mcp.AddTool(server, &mcp.Tool{Name: "douyin_user_profile", Title: "Get my Douyin profile", Description: "Read the current authenticated Douyin account's public profile information.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a UserProfileArgs) (*mcp.CallToolResult, map[string]any, error) {
		args := []string{"user", "profile"}
		if a.Extra != "" {
			args = append(args, "--extra", a.Extra)
		}
		return run(ctx, s.CLI, 90*time.Second, args...)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_user_likes", Title: "List my liked videos", Description: "Read the authenticated user's liked videos. Time bounds use Unix milliseconds. Keep pagination and output limited to the current request.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a UserTimelineArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.Count == 0 {
			a.Count = 20
		}
		if a.Count < 1 || a.Count > 30 {
			return nil, nil, errors.New("count must be between 1 and 30")
		}
		args := []string{"user", "likes", "--count", fmt.Sprint(a.Count)}
		if a.MinTime > 0 {
			args = append(args, "--min-time", fmt.Sprint(a.MinTime))
		}
		if a.MaxTime > 0 {
			args = append(args, "--max-time", fmt.Sprint(a.MaxTime))
		}
		return run(ctx, s.CLI, 90*time.Second, args...)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_user_favorites", Title: "List my favorite videos", Description: "Read the authenticated user's favorites (收藏), not liked videos. Time bounds use Unix microseconds, not milliseconds.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a UserTimelineArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.Count == 0 {
			a.Count = 20
		}
		if a.Count < 1 || a.Count > 30 {
			return nil, nil, errors.New("count must be between 1 and 30")
		}
		args := []string{"user", "favorites", "--count", fmt.Sprint(a.Count)}
		if a.MinTime > 0 {
			args = append(args, "--min-time", fmt.Sprint(a.MinTime))
		}
		if a.MaxTime > 0 {
			args = append(args, "--max-time", fmt.Sprint(a.MaxTime))
		}
		return run(ctx, s.CLI, 90*time.Second, args...)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_user_mutuals", Title: "List mutual follows", Description: "Read the authenticated user's mutual follows. Use the actual offset and returned pagination fields; do not infer or enumerate the full relationship graph.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a UserMutualsArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.Count == 0 {
			a.Count = 5
		}
		if a.Count < 1 || a.Count > 100 || a.Offset < 0 {
			return nil, nil, errors.New("count must be between 1 and 100 and offset must be non-negative")
		}
		return run(ctx, s.CLI, 90*time.Second, "user", "mutuals", "--count", fmt.Sprint(a.Count), "--offset", fmt.Sprint(a.Offset))
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_user_following", Title: "List accounts I follow", Description: "Read the authenticated user's following list. Time bounds and pagination cursor use Unix seconds, not milliseconds.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a UserFollowingArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.Count == 0 {
			a.Count = 5
		}
		if a.Count < 1 || a.Count > 100 || a.MinTime < 0 || a.MaxTime < 0 {
			return nil, nil, errors.New("count must be between 1 and 100 and timestamps must be non-negative")
		}
		args := []string{"user", "following", "--count", fmt.Sprint(a.Count), "--max-time", fmt.Sprint(a.MaxTime)}
		if a.MinTime > 0 {
			args = append(args, "--min-time", fmt.Sprint(a.MinTime))
		}
		return run(ctx, s.CLI, 90*time.Second, args...)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_user_follower_count", Title: "Get my follower count", Description: "Read the current public follower count of the authenticated account. This is a current count, not historical analytics.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, _ EmptyArgs) (*mcp.CallToolResult, map[string]any, error) {
		return run(ctx, s.CLI, 90*time.Second, "user", "follower-count")
	})

	mcp.AddTool(server, &mcp.Tool{Name: "douyin_video_list", Title: "List my Douyin videos", Description: "List the authenticated user's own published videos. Count is 1-30. Time bounds use Unix milliseconds. Use only actual returned IDs.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a VideoListArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.Count == 0 {
			a.Count = 20
		}
		if a.Count < 1 || a.Count > 30 {
			return nil, nil, errors.New("count must be between 1 and 30")
		}
		args := []string{"video", "list", "--count", fmt.Sprint(a.Count)}
		if a.MinTime > 0 {
			args = append(args, "--min-time", fmt.Sprint(a.MinTime))
		}
		if a.MaxTime > 0 {
			args = append(args, "--max-time", fmt.Sprint(a.MaxTime))
		}
		return run(ctx, s.CLI, 90*time.Second, args...)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_video_get", Title: "Get Douyin video details", Description: "Get details for a published video using its numeric published video ID. Do not use the encrypted media ID returned by video upload.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a VideoIDArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.VideoID <= 0 {
			return nil, nil, errors.New("video_id must be a positive numeric published video ID")
		}
		return run(ctx, s.CLI, 90*time.Second, "video", "get", "--video-id", fmt.Sprint(a.VideoID))
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_video_text", Title: "Get Douyin video text", Description: "Get the high-quality text/transcript for a published video by numeric published video ID.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a VideoIDArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.VideoID <= 0 {
			return nil, nil, errors.New("video_id must be a positive numeric published video ID")
		}
		return run(ctx, s.CLI, 90*time.Second, "video", "text", "--video-id", fmt.Sprint(a.VideoID))
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_video_parse", Title: "Parse Douyin video text", Description: "Use the CLI's video parse command to retrieve the high-quality text for a published video. It uses the same endpoint as video text; do not claim to download the video file.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a VideoIDArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.VideoID <= 0 {
			return nil, nil, errors.New("video_id must be a positive numeric published video ID")
		}
		return run(ctx, s.CLI, 90*time.Second, "video", "parse", "--video-id", fmt.Sprint(a.VideoID))
	})

	mcp.AddTool(server, &mcp.Tool{Name: "douyin_search_video", Title: "Search Douyin videos", Description: "Search public Douyin videos. Sort type: 0 comprehensive, 1 most liked, 2 newest. Use returned cursor and search identifiers for pagination.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a SearchVideoArgs) (*mcp.CallToolResult, map[string]any, error) {
		if strings.TrimSpace(a.Keyword) == "" {
			return nil, nil, errors.New("keyword is required")
		}
		if a.Count == 0 {
			a.Count = 10
		}
		if a.Count < 1 || a.Count > 50 {
			return nil, nil, errors.New("count must be between 1 and 50")
		}
		if a.SortType < 0 || a.SortType > 2 {
			return nil, nil, errors.New("sort_type must be 0, 1 or 2")
		}
		if a.PublishTime != 0 && a.PublishTime != 1 && a.PublishTime != 7 && a.PublishTime != 180 {
			return nil, nil, errors.New("publish_time must be 0, 1, 7 or 180")
		}
		args := []string{"search", "video", "--keyword", a.Keyword, "--count", fmt.Sprint(a.Count), "--sort-type", fmt.Sprint(a.SortType)}
		if a.Cursor > 0 {
			args = append(args, "--cursor", fmt.Sprint(a.Cursor))
		}
		if a.SearchID != "" {
			args = append(args, "--search-id", a.SearchID)
		}
		if a.PublishTime > 0 {
			args = append(args, "--publish-time", fmt.Sprint(a.PublishTime))
		}
		return run(ctx, s.CLI, 90*time.Second, args...)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_search_all", Title: "Search Douyin content", Description: "Run V3 comprehensive Douyin search. Use the real search_id and cursor returned by the first page for pagination. Sort type: 0 relevance, 1 likes, 2 newest.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a SearchAllArgs) (*mcp.CallToolResult, map[string]any, error) {
		if strings.TrimSpace(a.Keyword) == "" {
			return nil, nil, errors.New("keyword is required")
		}
		if a.Count == 0 {
			a.Count = 5
		}
		if a.Count < 1 || a.Count > 50 {
			return nil, nil, errors.New("count must be between 1 and 50")
		}
		if a.SortType < 0 || a.SortType > 2 {
			return nil, nil, errors.New("sort_type must be 0, 1 or 2")
		}
		if a.PublishTime != 0 && a.PublishTime != 1 && a.PublishTime != 7 && a.PublishTime != 180 {
			return nil, nil, errors.New("publish_time must be 0, 1, 7 or 180")
		}
		if a.Duration != "" && a.Duration != "0" && a.Duration != "1~5" && a.Duration != "5~10000" {
			return nil, nil, errors.New("duration must be 0, 1~5 or 5~10000")
		}
		args := []string{"search", "all", "--keyword", a.Keyword, "--count", fmt.Sprint(a.Count), "--sort-type", fmt.Sprint(a.SortType)}
		if a.Cursor > 0 {
			args = append(args, "--cursor", fmt.Sprint(a.Cursor))
		}
		if a.SearchID != "" {
			args = append(args, "--search-id", a.SearchID)
		}
		if a.PublishTime > 0 {
			args = append(args, "--publish-time", fmt.Sprint(a.PublishTime))
		}
		if a.Duration != "" {
			args = append(args, "--duration", a.Duration)
		}
		return run(ctx, s.CLI, 90*time.Second, args...)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_search_image_text", Title: "Search Douyin image-text posts", Description: "Search public Douyin image-text posts. Sort type: 0 comprehensive, 1 most liked, 2 newest.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a SearchImageTextArgs) (*mcp.CallToolResult, map[string]any, error) {
		if strings.TrimSpace(a.Keyword) == "" {
			return nil, nil, errors.New("keyword is required")
		}
		if a.Count == 0 {
			a.Count = 10
		}
		if a.Count < 1 || a.Count > 50 {
			return nil, nil, errors.New("count must be between 1 and 50")
		}
		if a.SortType < 0 || a.SortType > 2 {
			return nil, nil, errors.New("sort_type must be 0, 1 or 2")
		}
		args := []string{"search", "image-text", "--keyword", a.Keyword, "--count", fmt.Sprint(a.Count), "--sort-type", fmt.Sprint(a.SortType)}
		if a.Cursor > 0 {
			args = append(args, "--cursor", fmt.Sprint(a.Cursor))
		}
		if a.SearchID != "" {
			args = append(args, "--search-id", a.SearchID)
		}
		return run(ctx, s.CLI, 90*time.Second, args...)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_search_users", Title: "Search Douyin users", Description: "Search Douyin users by keyword. Subsequent pages must reuse the search_id returned by the first page. Treat user data as personal information and only show relevant summaries.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a SearchUsersArgs) (*mcp.CallToolResult, map[string]any, error) {
		if strings.TrimSpace(a.Keyword) == "" {
			return nil, nil, errors.New("keyword is required")
		}
		if a.Count == 0 {
			a.Count = 5
		}
		if a.Count < 1 || a.Count > 50 {
			return nil, nil, errors.New("count must be between 1 and 50")
		}
		args := []string{"search", "users", "--keyword", a.Keyword, "--count", fmt.Sprint(a.Count)}
		if a.Cursor > 0 {
			args = append(args, "--cursor", fmt.Sprint(a.Cursor))
		}
		if a.SearchID != "" {
			args = append(args, "--search-id", a.SearchID)
		}
		if a.Filter != "" {
			args = append(args, "--filter", a.Filter)
		}
		return run(ctx, s.CLI, 90*time.Second, args...)
	})

	mcp.AddTool(server, &mcp.Tool{Name: "douyin_comment_list", Title: "List comments on a Douyin video", Description: "List comments for an actual published video ID. Use returned comment IDs for replies; never guess IDs.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a CommentListArgs) (*mcp.CallToolResult, map[string]any, error) {
		if strings.TrimSpace(a.VideoID) == "" {
			return nil, nil, errors.New("video_id is required")
		}
		if a.PageSize == 0 {
			a.PageSize = 20
		}
		if a.PageSize < 1 || a.PageSize > 50 {
			return nil, nil, errors.New("page_size must be between 1 and 50")
		}
		if a.PageToken == "" {
			a.PageToken = "0"
		}
		return run(ctx, s.CLI, 90*time.Second, "comment", "list", "--video-id", a.VideoID, "--page-size", fmt.Sprint(a.PageSize), "--page-token", a.PageToken)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_comment_reply_list", Title: "List replies to a Douyin comment", Description: "List replies for an actual parent comment ID on an actual published video. Use real IDs from previous results.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a CommentReplyListArgs) (*mcp.CallToolResult, map[string]any, error) {
		if strings.TrimSpace(a.VideoID) == "" || strings.TrimSpace(a.CommentID) == "" {
			return nil, nil, errors.New("video_id and comment_id are required")
		}
		if a.PageSize == 0 {
			a.PageSize = 20
		}
		if a.PageSize < 1 || a.PageSize > 50 {
			return nil, nil, errors.New("page_size must be between 1 and 50")
		}
		if a.PageToken == "" {
			a.PageToken = "0"
		}
		return run(ctx, s.CLI, 90*time.Second, "comment", "reply-list", "--video-id", a.VideoID, "--comment-id", a.CommentID, "--page-size", fmt.Sprint(a.PageSize), "--page-token", a.PageToken)
	})

	mcp.AddTool(server, &mcp.Tool{Name: "douyin_history_video", Title: "Read Douyin video viewing history", Description: "Read the authenticated user's video viewing history. Time bounds use Unix milliseconds. Only retrieve pages needed for the current request.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a HistoryVideoArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.Count == 0 {
			a.Count = 20
		}
		if a.Count < 1 || a.Count > 30 {
			return nil, nil, errors.New("count must be between 1 and 30")
		}
		args := []string{"history", "video", "--count", fmt.Sprint(a.Count)}
		if a.MinTime > 0 {
			args = append(args, "--min-time", fmt.Sprint(a.MinTime))
		}
		if a.MaxTime > 0 {
			args = append(args, "--max-time", fmt.Sprint(a.MaxTime))
		}
		return run(ctx, s.CLI, 90*time.Second, args...)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_history_live", Title: "Read Douyin live viewing history", Description: "Read the authenticated user's live viewing history, using the real cursor returned by the previous page.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a HistoryLiveArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.Count == 0 {
			a.Count = 20
		}
		if a.Count < 1 || a.Count > 20 {
			return nil, nil, errors.New("count must be between 1 and 20")
		}
		return run(ctx, s.CLI, 90*time.Second, "history", "live", "--count", fmt.Sprint(a.Count), "--cursor", fmt.Sprint(a.Cursor))
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_history_comment", Title: "Read Douyin comment history", Description: "Read the authenticated user's comment history. The API's timestamp unit must be treated as documented by the CLI; do not infer seconds or milliseconds.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a HistoryCommentArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.Count == 0 {
			a.Count = 20
		}
		if a.StartTime < 0 || a.EndTime <= a.StartTime {
			return nil, nil, errors.New("end_time must be greater than start_time")
		}
		return run(ctx, s.CLI, 90*time.Second, "history", "comment", "--count", fmt.Sprint(a.Count), "--start-time", fmt.Sprint(a.StartTime), "--end-time", fmt.Sprint(a.EndTime))
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_history_search", Title: "Read Douyin search history", Description: "Read the authenticated user's search history. start_time and end_time are Unix timestamps in seconds; end_time must be greater.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a HistorySearchArgs) (*mcp.CallToolResult, map[string]any, error) {
		if a.Count == 0 {
			a.Count = 20
		}
		if a.StartTime < 0 || a.EndTime <= a.StartTime {
			return nil, nil, errors.New("end_time must be greater than start_time")
		}
		return run(ctx, s.CLI, 90*time.Second, "history", "search", "--count", fmt.Sprint(a.Count), "--start-time", fmt.Sprint(a.StartTime), "--end-time", fmt.Sprint(a.EndTime))
	})

	mcp.AddTool(server, &mcp.Tool{Name: "douyin_create_video_upload_link", Title: "Create secure video upload link", Description: "Create a one-time, 30-minute upload link for a video file from the user's computer. Maximum size is 1 GiB; allowed formats are MP4, MOV and M4V. This only stores a temporary file on this server and does not upload or publish it to Douyin.", Annotations: localAction}, func(ctx context.Context, _ *mcp.CallToolRequest, _ EmptyArgs) (*mcp.CallToolResult, map[string]any, error) {
		ticket, link, err := s.Upload.Create("video")
		if err != nil {
			return nil, nil, err
		}
		return nil, map[string]any{"upload_id": ticket.ID, "upload_url": link, "expires_at": ticket.ExpiresAt.Format(time.RFC3339), "max_size": "1 GiB", "allowed_formats": []string{"mp4", "mov", "m4v"}}, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_create_image_upload_link", Title: "Create secure cover image upload link", Description: "Create a one-time, 30-minute upload link for a cover image from the user's computer. Maximum size is 25 MiB; allowed formats are JPG, JPEG, PNG and WebP. This does not upload the image to Douyin yet.", Annotations: localAction}, func(ctx context.Context, _ *mcp.CallToolRequest, _ EmptyArgs) (*mcp.CallToolResult, map[string]any, error) {
		ticket, link, err := s.Upload.Create("image")
		if err != nil {
			return nil, nil, err
		}
		return nil, map[string]any{"upload_id": ticket.ID, "upload_url": link, "expires_at": ticket.ExpiresAt.Format(time.RFC3339), "max_size": "25 MiB", "allowed_formats": []string{"jpg", "jpeg", "png", "webp"}}, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_search_vision", Title: "Search Douyin using an image", Description: "Search Douyin V3 by an image already uploaded to the private upload area. The image is sent to Douyin's image-search API. This endpoint requires accurate real mobile-device context; never guess or synthesize these fields. Only use it when the user supplied the actual device attributes. Image size must be 5 MiB or smaller.", Annotations: readOnly}, func(ctx context.Context, _ *mcp.CallToolRequest, a SearchVisionArgs) (*mcp.CallToolResult, map[string]any, error) {
		ticket, err := s.Upload.Get(a.UploadID)
		if err != nil {
			return nil, nil, errors.New("image upload_id was not found")
		}
		if ticket.Kind != "image" || ticket.Status != "uploaded" || time.Now().After(ticket.ExpiresAt) {
			return nil, nil, errors.New("image upload is not ready, has expired, or is not an image")
		}
		if ticket.Size > 5<<20 {
			return nil, nil, errors.New("Douyin V3 image search accepts images up to 5 MiB")
		}
		fields := map[string]string{
			"device_brand": a.DeviceBrand, "ac": a.AC, "host_abi": a.HostABI,
			"device_type": a.DeviceType, "is_android_fold": a.IsAndroidFold,
			"os_version": a.OSVersion, "os_api": a.OSAPI, "resolution": a.Resolution,
			"is_android_pad": a.IsAndroidPad, "language": a.Language, "os": a.OS,
			"cpu_support64": a.CPUSupport64, "device_platform": a.DevicePlatform, "dpi": a.DPI,
		}
		for key, value := range fields {
			if strings.TrimSpace(value) == "" {
				return nil, nil, fmt.Errorf("real mobile device context field %q is required; do not guess it", key)
			}
		}
		contextJSON, err := json.Marshal(fields)
		if err != nil {
			return nil, nil, err
		}
		return run(ctx, s.CLI, 2*time.Minute, "search", "vision", "--image", ticket.Path, "--device-context", string(contextJSON))
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_prepare_video_upload", Title: "Prepare Douyin video upload", Description: s.approvalDescription("Prepare uploading a file that has already been transferred to the private one-time upload area. Returns exact file metadata and a private browser approval URL. Do not upload until the owner approves in the browser.", "Prepare the exact media upload; call douyin_confirm_write to request native approval."), Annotations: localAction}, func(ctx context.Context, _ *mcp.CallToolRequest, a PrepareUploadArgs) (*mcp.CallToolResult, map[string]any, error) {
		r, d, e := s.prepareUpload(a.UploadID, "video")
		return s.finalizePreparation(ctx, r, d, e)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_prepare_image_upload", Title: "Prepare Douyin cover image upload", Description: s.approvalDescription("Prepare uploading a file that has already been transferred to the private one-time upload area. Returns exact file metadata and a private browser approval URL. Do not upload until the owner approves in the browser.", "Prepare the exact cover upload; call douyin_confirm_write to request native approval."), Annotations: localAction}, func(ctx context.Context, _ *mcp.CallToolRequest, a PrepareUploadArgs) (*mcp.CallToolResult, map[string]any, error) {
		r, d, e := s.prepareUpload(a.UploadID, "image")
		return s.finalizePreparation(ctx, r, d, e)
	})

	mcp.AddTool(server, &mcp.Tool{Name: "douyin_prepare_write", Title: "Prepare a Douyin write operation", Description: s.prepareWriteDescription(), Annotations: localAction}, func(ctx context.Context, req *mcp.CallToolRequest, a PrepareWriteArgs) (*mcp.CallToolResult, map[string]any, error) {
		r, d, e := s.prepareWrite(a)
		return s.finalizePreparation(ctx, r, d, e)
	})
	mcp.AddTool(server, &mcp.Tool{Name: "douyin_confirm_write", Title: "Confirm and execute a Douyin write operation", Description: s.approvalDescription("Execute a previously prepared write exactly once. Only call after the owner approves the exact operation in the separate browser page. The server enforces approval. Never retry if the outcome is uncertain.", "Execute the prepared operation once using the standard client confirmation UI. Pass the exact unchanged summary and code. The client must obtain user approval before calling. Never fabricate approval or retry uncertain results."), Annotations: writeAction}, func(ctx context.Context, req *mcp.CallToolRequest, a ConfirmWriteArgs) (*mcp.CallToolResult, map[string]any, error) {
		if s.nativeOnly {
			return s.clientConfirmWrite(ctx, req, a)
		}
		return s.confirmWrite(ctx, a)
	})

	s.registerApprovalProbe(server)
	s.registerAvatarQueries(server, readOnly)
	s.registerAvatarWrites(server, localAction)
	s.filterCLITools(server)

	return server
}

// readLoginQRImage accepts QR files inside the auth data directory or the
// official CLI's fixed /tmp/douyin-login-*.png output location. It rejects
// symlinks, arbitrary temporary paths, non-regular files and oversized images.
func readLoginQRImage(path, authDir string) ([]byte, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("empty QR image path")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(authDir, path)
	}
	qrPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	within := func(root, candidate string) bool {
		rel, err := filepath.Rel(root, candidate)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
	}
	authRoot, err := filepath.Abs(authDir)
	if err != nil {
		return nil, err
	}
	tempRoot, err := filepath.Abs(os.TempDir())
	if err != nil {
		return nil, err
	}
	allowed := within(authRoot, qrPath)
	base := filepath.Base(qrPath)
	if !allowed && within(tempRoot, qrPath) &&
		strings.HasPrefix(base, "douyin-login-") && strings.HasSuffix(base, ".png") {
		allowed = true
	}
	if !allowed {
		return nil, errors.New("QR image path is outside approved locations")
	}
	info, err := os.Lstat(qrPath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 2<<20 {
		return nil, errors.New("QR image is not a valid regular PNG file")
	}
	return os.ReadFile(qrPath)
}

func (s *Server) prepareUpload(uploadID, kind string) (*mcp.CallToolResult, map[string]any, error) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	if strings.TrimSpace(uploadID) == "" {
		return nil, nil, errors.New("upload_id is required")
	}
	ticket, err := s.Upload.Get(uploadID)
	if err != nil {
		return nil, nil, errors.New("upload_id was not found")
	}
	if ticket.Kind != kind || ticket.Status != "uploaded" || time.Now().After(ticket.ExpiresAt) {
		return nil, nil, errors.New("upload is not ready, has expired, or is the wrong media type")
	}
	operation := "video.upload"
	label := "视频"
	if kind == "image" {
		operation, label = "video.upload-image", "封面图片"
	}
	if err := s.requireOperation(operation); err != nil {
		return nil, nil, err
	}
	code, err := confirmationCode()
	if err != nil {
		return nil, nil, err
	}
	summary := fmt.Sprintf("向抖音上传%s：%s\n文件大小：%d 字节\nSHA-256：%s", label, ticket.Name, ticket.Size, ticket.SHA256)
	pending := pendingWrite{
		Code: code, UserID: s.UserID, Operation: operation,
		Arguments: map[string]any{"upload_id": ticket.ID, "file_path": ticket.Path, "name": ticket.Name, "size": ticket.Size, "sha256": ticket.SHA256},
		Summary:   summary, Status: "pending", CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(10 * time.Minute),
	}
	data, err := json.Marshal(pending)
	if err != nil {
		return nil, nil, err
	}
	if err := s.DB.Put("pending_writes", []byte(code), data); err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{
		"status": "owner_approval_required", "operation": operation, "summary": summary,
		"confirmation_code": code, "approval_url": s.BaseURL + "/approve/" + code,
		"expires_at":   pending.ExpiresAt.Format(time.RFC3339),
		"instructions": "用户必须打开 approval_url，核对文件名、大小和 SHA-256，并使用当前登录的邮箱账号明确批准。批准前服务器会拒绝执行。",
	}, nil
}

func (s *Server) prepareWrite(a PrepareWriteArgs) (*mcp.CallToolResult, map[string]any, error) {
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	if err := s.requireOperation(a.Operation); err != nil {
		return nil, nil, err
	}
	summary := ""
	args := map[string]any{}
	switch a.Operation {
	case "auth.logout":
		summary = "退出当前 Douyin CLI 登录态，并删除本服务保存的本地授权凭据。不会删除抖音账号或作品。"
	case "comment.create":
		if a.VideoID == "" || strings.TrimSpace(a.Text) == "" {
			return nil, nil, errors.New("comment.create requires video_id and non-empty text")
		}
		args["video_id"], args["text"] = a.VideoID, a.Text
		summary = fmt.Sprintf("在作品 %s 下创建一级评论：\n%s", a.VideoID, a.Text)
	case "comment.reply":
		if a.VideoID == "" || a.CommentID == "" || strings.TrimSpace(a.Text) == "" {
			return nil, nil, errors.New("comment.reply requires video_id, comment_id and non-empty text")
		}
		args["video_id"], args["comment_id"], args["text"] = a.VideoID, a.CommentID, a.Text
		summary = fmt.Sprintf("回复作品 %s 的评论 %s：\n%s", a.VideoID, a.CommentID, a.Text)
	case "video.publish":
		if a.VideoID == "" || strings.TrimSpace(a.Title) == "" {
			return nil, nil, errors.New("video.publish requires the encrypted uploaded video_id and final title")
		}
		if len([]rune(a.Title)) > 1000 {
			return nil, nil, errors.New("video title must not exceed 1000 characters")
		}
		if a.CoverTSP != nil && *a.CoverTSP < 0 {
			return nil, nil, errors.New("cover_tsp must be non-negative")
		}
		if a.PrivateStatus == nil || *a.PrivateStatus < 0 || *a.PrivateStatus > 2 {
			return nil, nil, errors.New("private_status is required: 0 public, 1 private, or 2 friends")
		}
		if a.DownloadType == nil || *a.DownloadType < 0 || *a.DownloadType > 1 {
			return nil, nil, errors.New("download_type is required: 0 allow downloads or 1 disallow downloads")
		}
		args["video_id"], args["text"] = a.VideoID, a.Title
		args["private_status"] = *a.PrivateStatus
		args["download_type"] = *a.DownloadType
		if a.CoverTSP != nil && *a.CoverTSP > 0 {
			args["cover_tsp"] = *a.CoverTSP
		}
		if a.CustomCoverImageID != "" {
			args["custom_cover_image_url"] = a.CustomCoverImageID
		}
		visibility := map[int]string{0: "公开", 1: "仅自己可见", 2: "好友可见"}[*a.PrivateStatus]
		downloadLabel := "允许下载"
		if *a.DownloadType == 1 {
			downloadLabel = "禁止下载"
		}
		summary = fmt.Sprintf("投稿已上传的视频 %s\n可见范围：%s\n下载设置：%s\n标题：%s", a.VideoID, visibility, downloadLabel, a.Title)
		if a.CoverTSP != nil && *a.CoverTSP > 0 {
			summary += fmt.Sprintf("\n封面帧：%.2f 秒", *a.CoverTSP)
		}
		if a.CustomCoverImageID != "" {
			summary += "\n自定义封面 image_id：" + a.CustomCoverImageID
		}
	default:
		return nil, nil, errors.New("unsupported operation; allowed: auth.logout, comment.create, comment.reply, video.publish")
	}
	code, err := confirmationCode()
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	pending := pendingWrite{
		Code: code, UserID: s.UserID, Operation: a.Operation, Arguments: args, Summary: summary,
		Status: "pending", CreatedAt: now, ExpiresAt: now.Add(10 * time.Minute),
	}
	data, err := json.Marshal(pending)
	if err != nil {
		return nil, nil, err
	}
	if err := s.DB.Put("pending_writes", []byte(code), data); err != nil {
		return nil, nil, err
	}
	return nil, map[string]any{
		"status":            "owner_approval_required",
		"operation":         a.Operation,
		"summary":           summary,
		"confirmation_code": code,
		"approval_url":      s.BaseURL + "/approve/" + code,
		"expires_at":        pending.ExpiresAt.Format(time.RFC3339),
		"instructions":      "请展示完整 summary 和 approval_url。用户必须使用当前登录的邮箱账号在独立网页核对并明确批准。不得在聊天中索取密码。",
	}, nil
}

func (s *Server) confirmWrite(ctx context.Context, a ConfirmWriteArgs) (*mcp.CallToolResult, map[string]any, error) {
	if s.nativeOnly {
		return nil, nil, errors.New("legacy approval disabled")
	}
	s.accountMu.Lock()
	defer s.accountMu.Unlock()
	code := strings.ToUpper(strings.TrimSpace(a.ConfirmationCode))
	if code == "" {
		return nil, nil, errors.New("confirmation code required")
	}
	pending, err := claimPendingForUser(s.DB, code, s.UserID)
	if err != nil {
		return nil, nil, err
	}

	return s.executeClaimedWrite(ctx, pending)
}

// executeClaimedWrite is shared by approval transports. The caller must hold
// accountMu and must have atomically claimed the immutable pending operation.
func (s *Server) executeClaimedWrite(ctx context.Context, pending pendingWrite) (*mcp.CallToolResult, map[string]any, error) {
	code := pending.Code
	if err := s.requireOperation(pending.Operation); err != nil {
		pending.Status = "denied"
		_ = savePending(s.DB, code, pending)
		return nil, nil, err
	}
	var err error
	var result map[string]any
	switch pending.Operation {
	case "self.update":
		return nil, nil, errors.New("CLI maintenance is disabled; deploy a tested server release")
	case "auth.logout":
		s.login = nil
		if err = s.invalidatePending(); err != nil {
			break
		}
		result, err = s.CLI.Run(ctx, 90*time.Second, "auth", "logout")
	case "comment.create":
		result, err = s.CLI.Run(ctx, 2*time.Minute, "comment", "create", "--video-id", stringArg(pending.Arguments, "video_id"), "--text", stringArg(pending.Arguments, "text"), "--yes")
	case "comment.reply":
		result, err = s.CLI.Run(ctx, 2*time.Minute, "comment", "reply", "--video-id", stringArg(pending.Arguments, "video_id"), "--comment-id", stringArg(pending.Arguments, "comment_id"), "--text", stringArg(pending.Arguments, "text"), "--yes")
	case "video.upload":
		if err = s.Upload.Claim(stringArg(pending.Arguments, "upload_id"), stringArg(pending.Arguments, "file_path"), stringArg(pending.Arguments, "sha256")); err != nil {
			break
		}
		result, err = s.CLI.Run(ctx, 45*time.Minute, "video", "upload", "--file", stringArg(pending.Arguments, "file_path"), "--yes")
		if err == nil {
			if markErr := s.Upload.MarkSubmitted(stringArg(pending.Arguments, "upload_id")); markErr != nil {
				err = fmt.Errorf("Douyin accepted the video upload but local state update failed; do not retry: %w", markErr)
			}
		}
	case "video.upload-image":
		if err = s.Upload.Claim(stringArg(pending.Arguments, "upload_id"), stringArg(pending.Arguments, "file_path"), stringArg(pending.Arguments, "sha256")); err != nil {
			break
		}
		result, err = s.CLI.Run(ctx, 15*time.Minute, "video", "upload-image", "--file", stringArg(pending.Arguments, "file_path"), "--yes")
		if err == nil {
			if markErr := s.Upload.MarkSubmitted(stringArg(pending.Arguments, "upload_id")); markErr != nil {
				err = fmt.Errorf("Douyin accepted the image upload but local state update failed; do not retry: %w", markErr)
			}
		}
	case "video.publish":
		payload, marshalErr := json.Marshal(pending.Arguments)
		if marshalErr != nil {
			err = marshalErr
		} else {
			result, err = s.CLI.Run(ctx, 45*time.Minute, "video", "publish", "--data", string(payload), "--yes")
		}
	default:
		result, err = s.executeAvatarWrite(ctx, pending)
	}
	if err != nil {
		pending.Status = "outcome_unknown"
		pending.Result = result
		_ = savePending(s.DB, code, pending)
		return nil, map[string]any{
			"status":            "outcome_unknown",
			"message":           err.Error(),
			"warning":           "Do not retry this write. Check the Douyin account and actual operation result first.",
			"result":            result,
			"confirmation_code": code,
		}, nil
	}
	pending.Status = "completed"
	pending.Result = result
	if err := savePending(s.DB, code, pending); err != nil {
		return nil, nil, fmt.Errorf("operation may have completed but its result could not be persisted: %w; do not retry", err)
	}
	return nil, map[string]any{
		"status":    "completed",
		"operation": pending.Operation,
		"result":    result,
		"message":   "The confirmed Douyin operation completed. Report only the result fields returned by Douyin; do not infer public visibility or review approval.",
	}, nil
}

func claimPending(db *store.Store, code string) (pendingWrite, error) {
	return claimPendingForUser(db, code, "owner")
}

func claimPendingForUser(db *store.Store, code, userID string) (pendingWrite, error) {
	if userID == "" {
		userID = "owner"
	}
	var pending pendingWrite
	err := db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("pending_writes"))
		if b == nil {
			return errors.New("pending-write storage is unavailable")
		}
		raw := b.Get([]byte(code))
		if raw == nil {
			return errors.New("confirmation code is invalid or already used")
		}
		if err := json.Unmarshal(raw, &pending); err != nil {
			return err
		}
		owner := pending.UserID
		if owner == "" {
			owner = "owner"
		}
		if pending.Operation == "self.update" {
			return errors.New("CLI maintenance is disabled")
		}
		if owner != userID {
			return errors.New("operation does not belong to this account or is administrator-only")
		}
		if time.Now().After(pending.ExpiresAt) {
			_ = b.Delete([]byte(code))
			return errors.New("confirmation code expired; prepare the operation again")
		}
		if pending.Status != "approved" {
			return errors.New("browser approval required, or operation already used")
		}
		// Authorize at the atomic claim, not only at HTTP admission.
		// A policy change committed before this transaction must block execution.
		var policy oauth.AccountPolicy
		policies := tx.Bucket([]byte("account_policies"))
		if policies == nil {
			return errors.New("account policy storage unavailable")
		}
		accountID := userID
		if userID == "owner" {
			accountID = oauth.DefaultAccountID
		}
		rawPolicy := policies.Get([]byte(accountID))
		if rawPolicy == nil || json.Unmarshal(rawPolicy, &policy) != nil ||
			!accountAllows(policy, operationPermission(pending.Operation)) {
			return errors.New("account permission denied; operation has not been claimed")
		}
		pending.Status = "executing"
		updated, err := json.Marshal(pending)
		if err != nil {
			return err
		}
		return b.Put([]byte(code), updated)
	})
	return pending, err
}

func savePending(db *store.Store, code string, pending pendingWrite) error {
	data, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	return db.Put("pending_writes", []byte(code), data)
}

func stringArg(args map[string]any, key string) string {
	value, _ := args[key].(string)
	return value
}

func confirmationCode() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return strings.TrimRight(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b), "="), nil
}

func run(ctx context.Context, runner *cli.Runner, timeout time.Duration, args ...string) (*mcp.CallToolResult, map[string]any, error) {
	result, err := runner.Run(ctx, timeout, args...)
	if err != nil {
		return nil, result, err
	}
	return nil, result, nil
}

func boolPtr(v bool) *bool { return &v }

var _ = fmt.Sprintf

func getJSON(db *store.Store, bucket, key string, value any) error {
	data, err := db.Get(bucket, []byte(key))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

// Invalidate prepared and approved operations before any login transition.
func (s *Server) invalidatePending() error {
	epoch, err := confirmationCode()
	if err != nil {
		return err
	}
	s.avatarEpoch = epoch
	return s.DB.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("pending_writes"))
		var keys [][]byte
		if err := b.ForEach(func(k, v []byte) error {
			var p pendingWrite
			if err := json.Unmarshal(v, &p); err != nil {
				return err
			}
			if p.Status == "pending" || p.Status == "approved" || p.Status == "native_pending" {
				keys = append(keys, append([]byte(nil), k...))
			}
			return nil
		}); err != nil {
			return err
		}
		for _, k := range keys {
			if err := b.Delete(k); err != nil {
				return err
			}
		}
		return nil
	})
}
