package translate

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	defaultTencentEndpoint = "https://tmt.tencentcloudapi.com"
	tencentHost            = "tmt.tencentcloudapi.com"
	tencentService         = "tmt"
	tencentAction          = "TextTranslate"
	tencentVersion         = "2018-03-21"
	tencentRegion          = "ap-beijing"
)

// TencentTranslator calls Tencent Cloud TMT using pure-stdlib TC3-HMAC-SHA256 signing.
type TencentTranslator struct {
	SecretID  string
	SecretKey string
	Region    string
	Endpoint  string
	Client    *http.Client
	NowFunc   func() time.Time
}

// NewTencentTranslator constructs a TencentTranslator with user SecretId/SecretKey.
func NewTencentTranslator(secretID, secretKey string) *TencentTranslator {
	return &TencentTranslator{
		SecretID:  strings.TrimSpace(secretID),
		SecretKey: strings.TrimSpace(secretKey),
		Region:    tencentRegion,
		Endpoint:  defaultTencentEndpoint,
		Client:    &http.Client{Timeout: 8 * time.Second},
		NowFunc:   time.Now,
	}
}

func (t *TencentTranslator) Name() string { return "tencent" }

func (t *TencentTranslator) Translate(ctx context.Context, req Request) (*RichEntry, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, errors.New("待翻译文本不能为空")
	}
	if t.SecretID == "" || t.SecretKey == "" {
		return nil, &MissingCredentialsError{
			Provider: "腾讯云翻译",
			Hint:     "请在插件设置中填写 SecretId 与 SecretKey",
		}
	}

	from, to := req.From, req.To
	if from == "" || to == "" {
		from, to = DetectDirection(text)
	}

	bodyMap := map[string]any{
		"SourceText": text,
		"Source":     tencentLangCode(from, true),
		"Target":     tencentLangCode(to, false),
		"ProjectId":  0,
	}
	payload, err := json.Marshal(bodyMap)
	if err != nil {
		return nil, err
	}

	nowFn := t.NowFunc
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().UTC()
	timestamp := now.Unix()
	authHeader := BuildTC3Authorization(t.SecretID, t.SecretKey, tencentHost, tencentService, payload, now)

	endpoint := t.Endpoint
	if endpoint == "" {
		endpoint = defaultTencentEndpoint
	}
	region := t.Region
	if region == "" {
		region = tencentRegion
	}
	client := t.Client
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", authHeader)
	httpReq.Header.Set("Content-Type", "application/json; charset=utf-8")
	httpReq.Header.Set("Host", tencentHost)
	httpReq.Header.Set("X-TC-Action", tencentAction)
	httpReq.Header.Set("X-TC-Version", tencentVersion)
	httpReq.Header.Set("X-TC-Region", region)
	httpReq.Header.Set("X-TC-Timestamp", strconv.FormatInt(timestamp, 10))

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("腾讯云翻译请求失败 (HTTP %d)", resp.StatusCode)
	}
	return ParseTencentJSON(text, respBody)
}

// BuildTC3Authorization computes the Tencent Cloud API v3 TC3-HMAC-SHA256 Authorization header.
func BuildTC3Authorization(secretID, secretKey, host, service string, payload []byte, nowUTC time.Time) string {
	timestamp := strconv.FormatInt(nowUTC.Unix(), 10)
	date := nowUTC.Format("2006-01-02")

	canonicalHeaders := fmt.Sprintf("content-type:application/json; charset=utf-8\nhost:%s\n", strings.ToLower(host))
	signedHeaders := "content-type;host"
	hashedPayload := sha256Hex(payload)

	canonicalRequest := strings.Join([]string{
		http.MethodPost,
		"/",
		"",
		canonicalHeaders,
		signedHeaders,
		hashedPayload,
	}, "\n")

	credentialScope := fmt.Sprintf("%s/%s/tc3_request", date, service)
	stringToSign := strings.Join([]string{
		"TC3-HMAC-SHA256",
		timestamp,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	secretDate := hmacSHA256([]byte("TC3"+secretKey), date)
	secretService := hmacSHA256(secretDate, service)
	secretSigning := hmacSHA256(secretService, "tc3_request")
	signature := hex.EncodeToString(hmacSHA256(secretSigning, stringToSign))

	return fmt.Sprintf("TC3-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		secretID, credentialScope, signedHeaders, signature)
}

// ParseTencentJSON parses Tencent TMT TextTranslate JSON responses.
func ParseTencentJSON(query string, body []byte) (*RichEntry, error) {
	var raw struct {
		Response struct {
			TargetText string `json:"TargetText"`
			Source     string `json:"Source"`
			Target     string `json:"Target"`
			Error      *struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
		} `json:"Response"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("解析腾讯云翻译响应失败: %w", err)
	}
	if raw.Response.Error != nil {
		return nil, fmt.Errorf("腾讯云翻译错误 (%s): %s", raw.Response.Error.Code, raw.Response.Error.Message)
	}
	target := strings.TrimSpace(raw.Response.TargetText)
	if target == "" {
		return nil, errors.New("腾讯云翻译返回空译文")
	}
	return &RichEntry{
		Query:        query,
		IsSentence:   !IsSingleWord(query),
		DetectedLang: NormalizeLangCode(raw.Response.Source),
		TargetLang:   NormalizeLangCode(raw.Response.Target),
		Translation:  target,
		Source:       "腾讯云翻译 TMT",
	}, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, msg string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(msg))
	return mac.Sum(nil)
}

func tencentLangCode(lang string, allowAuto bool) string {
	switch NormalizeLangCode(lang) {
	case LangZhHans:
		return "zh"
	case LangZhHant:
		return "zh-TW"
	case LangEn:
		return "en"
	case LangJa:
		return "ja"
	case LangKo:
		return "ko"
	case LangFr:
		return "fr"
	case LangDe:
		return "de"
	case LangEs:
		return "es"
	case LangRu:
		return "ru"
	default:
		if allowAuto {
			return "auto"
		}
		return "zh"
	}
}
