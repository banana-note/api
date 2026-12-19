package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/banana-note/api/internal/document"
	"github.com/banana-note/api/internal/notes"
	"github.com/gin-gonic/gin"
)

const maxBody = 1_048_576

var failures = map[string]struct {
	status  int
	message string
}{
	"INVALID_REQUEST":            {400, "请求格式不正确。"},
	"LOCAL_ACCESS_REJECTED":      {403, "仅允许已配置的本机访问。"},
	"NOTE_NOT_FOUND":             {404, "找不到这篇笔记。"},
	"ROUTE_NOT_FOUND":            {404, "接口不存在。"},
	"METHOD_NOT_ALLOWED":         {405, "此接口不支持该请求方法。"},
	"REVISION_CONFLICT":          {409, "这篇笔记已在其他窗口更新。"},
	"REVISION_LIMIT_REACHED":     {409, "笔记修订已达上限，无法继续保存。"},
	"PAYLOAD_TOO_LARGE":          {413, "请求内容过大。"},
	"UNSUPPORTED_MEDIA_TYPE":     {415, "请使用未压缩的 JSON 请求。"},
	"UNSUPPORTED_SCHEMA_VERSION": {422, "不支持此内容格式版本。"},
	"INVALID_CONTENT":            {422, "正文格式不正确。"},
	"CONTENT_LIMIT_EXCEEDED":     {422, "正文超过大小、文字或节点限制。"},
	"STORED_SCHEMA_UNSUPPORTED":  {409, "当前版本无法打开已保存的笔记。"},
	"STORED_CONTENT_INVALID":     {500, "已保存的正文无效，已停止操作以保护内容。"},
	"STORAGE_UNAVAILABLE":        {503, "暂时无法连接存储，写入结果需要核对。"},
	"INTERNAL_ERROR":             {500, "服务暂时无法完成请求。"},
}

func fail(c *gin.Context, err error) {
	var e *notes.Error
	if !errors.As(err, &e) {
		e = notes.Fail("INTERNAL_ERROR")
	}
	f, ok := failures[e.Code]
	if !ok {
		e = notes.Fail("INTERNAL_ERROR")
		f = failures[e.Code]
	}
	details := e.Details
	if details == nil {
		details = map[string]any{}
	}
	c.Set("errorCode", e.Code)
	c.AbortWithStatusJSON(f.status, gin.H{"error": gin.H{"code": e.Code, "message": f.message, "details": details}})
}

func localHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host == "127.0.0.1" || host == "localhost" || host == "[::1]" || host == "::1"
}

func New(service *notes.Service, origins []string, log *slog.Logger) *gin.Engine {
	r := gin.New()
	r.HandleMethodNotAllowed = true
	r.Use(func(c *gin.Context) {
		start := time.Now()
		c.Header("Cache-Control", "no-store")
		defer func() {
			if recover() != nil {
				fail(c, notes.Fail("INTERNAL_ERROR"))
			}
			code, _ := c.Get("errorCode")
			log.Info("request", "method", c.Request.Method, "route", c.FullPath(), "status", c.Writer.Status(), "code", code, "duration", time.Since(start))
		}()
		if !localHost(c.Request.Host) {
			fail(c, notes.Fail("LOCAL_ACCESS_REJECTED"))
			return
		}
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			origin := c.GetHeader("Origin")
			allowed := origin == ""
			for _, o := range origins {
				allowed = allowed || origin == o
			}
			if !allowed {
				fail(c, notes.Fail("LOCAL_ACCESS_REJECTED"))
				return
			}
		}
		c.Next()
	})
	r.NoRoute(func(c *gin.Context) { fail(c, notes.Fail("ROUTE_NOT_FOUND")) })
	r.NoMethod(func(c *gin.Context) { fail(c, notes.Fail("METHOD_NOT_ALLOWED")) })
	r.POST("/api/notes", func(c *gin.Context) {
		m, ok := readBody(c)
		if !ok {
			return
		}
		id, valid := m["id"].(string)
		if !valid || len(m) != 1 {
			fail(c, notes.Fail("INVALID_REQUEST"))
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		n, created, err := service.Create(ctx, id)
		if err != nil {
			fail(c, err)
			return
		}
		status := http.StatusOK
		if created {
			status = http.StatusCreated
		}
		c.Header("Location", "/api/notes/"+n.ID)
		c.JSON(status, n)
	})
	r.GET("/api/notes/:id", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		n, err := service.Get(ctx, c.Param("id"))
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, n)
	})
	r.PUT("/api/notes/:id", func(c *gin.Context) {
		m, ok := readBody(c)
		if !ok {
			return
		}
		version, vOK := document.Integer(m["schemaVersion"])
		revision, rOK := document.Integer(m["expectedRevision"])
		if !vOK || !rOK || len(m) != 3 || !document.Fields(m, "schemaVersion", "expectedRevision", "content") {
			fail(c, notes.Fail("INVALID_REQUEST"))
			return
		}
		content, err := json.Marshal(m["content"])
		if err != nil {
			fail(c, notes.Fail("INVALID_REQUEST"))
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
		defer cancel()
		n, err := service.Save(ctx, c.Param("id"), notes.SaveInput{SchemaVersion: version, ExpectedRevision: revision, Content: content})
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, n)
	})
	return r
}

func readBody(c *gin.Context) (map[string]any, bool) {
	media, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	encoding := strings.ToLower(c.GetHeader("Content-Encoding"))
	if err != nil || media != "application/json" || encoding != "" && encoding != "identity" {
		fail(c, notes.Fail("UNSUPPORTED_MEDIA_TYPE"))
		return nil, false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, maxBody))
	if err != nil {
		var large *http.MaxBytesError
		code := "INVALID_REQUEST"
		if errors.As(err, &large) {
			code = "PAYLOAD_TOO_LARGE"
		}
		fail(c, notes.Fail(code))
		return nil, false
	}
	v, err := document.Decode(raw)
	m, ok := v.(map[string]any)
	if err != nil || !ok {
		code := "INVALID_REQUEST"
		if errors.Is(err, document.ErrDepth) {
			code = "CONTENT_LIMIT_EXCEEDED"
		}
		fail(c, notes.Fail(code))
		return nil, false
	}
	return m, true
}
