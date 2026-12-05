package translate

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const defaultBaiduEndpoint = "https://fanyi-api.baidu.com/api/trans/vip/translate"

// BaiduTranslator calls the Baidu Translate Open API (general & dictionary editions).
type BaiduTranslator struct {
	AppID    string
	Secret   string
	Endpoint string
	Client   *http.Client
}

// NewBaiduTranslator constructs a BaiduTranslator with user credentials.
func NewBaiduTranslator(appID, secret string) *BaiduTranslator {
	return &BaiduTranslator{
		AppID:    strings.TrimSpace(appID),
		Secret:   strings.TrimSpace(secret),
		Endpoint: defaultBaiduEndpoint,
		Client:   &http.Client{Timeout: 8 * time.Second},
	}
}

func (b *BaiduTranslator) Name() string { return "baidu" }

func (b *BaiduTranslator) Translate(ctx context.Context, req Request) (*RichEntry, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return nil, errors.New("待翻译文本不能为空")
	}
	if b.AppID == "" || b.Secret == "" {
		return nil, &MissingCredentialsError{
			Provider: "百度翻译",
			Hint:     "请在插件设置中填写 AppID 与密钥",
		}
	}
	from, to := req.From, req.To
	if from == "" || to == "" {
		from, to = DetectDirection(text)
	}

	salt := strconv.FormatInt(time.Now().UnixNano(), 10)
	sign := BaiduSign(b.AppID, text, salt, b.Secret)

	form := url.Values{}
	form.Set("q", text)
	form.Set("from", baiduLangCode(from, true))
	form.Set("to", baiduLangCode(to, false))
	form.Set("appid", b.AppID)
	form.Set("salt", salt)
	form.Set("sign", sign)
	form.Set("dict", "1")

	endpoint := b.Endpoint
	if endpoint == "" {
		endpoint = defaultBaiduEndpoint
	}
	client := b.Client
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("百度翻译请求失败 (HTTP %d)", resp.StatusCode)
	}
	return ParseBaiduJSON(text, body)
}

// BaiduSign computes md5(appid + q + salt + secret) as lowercase hex.
func BaiduSign(appID, q, salt, secret string) string {
	sum := md5.Sum([]byte(appID + q + salt + secret))
	return hex.EncodeToString(sum[:])
}

// ParseBaiduJSON parses Baidu Translate general and dictionary edition JSON payloads.
func ParseBaiduJSON(query string, body []byte) (*RichEntry, error) {
	var raw struct {
		From        string `json:"from"`
		To          string `json:"to"`
		ErrorCode   string `json:"error_code"`
		ErrorMsg    string `json:"error_msg"`
		TransResult []struct {
			Src  string `json:"src"`
			Dst  string `json:"dst"`
			Dict string `json:"dict"`
		} `json:"trans_result"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("解析百度翻译响应失败: %w", err)
	}
	if raw.ErrorCode != "" && raw.ErrorCode != "52000" {
		return nil, fmt.Errorf("百度翻译错误 (%s): %s", raw.ErrorCode, baiduErrorHint(raw.ErrorCode, raw.ErrorMsg))
	}
	if len(raw.TransResult) == 0 {
		return nil, errors.New("百度翻译返回空结果")
	}

	lines := make([]string, 0, len(raw.TransResult))
	for _, r := range raw.TransResult {
		if dst := strings.TrimSpace(r.Dst); dst != "" {
			lines = append(lines, dst)
		}
	}
	entry := &RichEntry{
		Query:        query,
		IsSentence:   !IsSingleWord(query),
		DetectedLang: NormalizeLangCode(raw.From),
		TargetLang:   NormalizeLangCode(raw.To),
		Translation:  strings.Join(lines, "\n"),
		Source:       "百度翻译",
	}

	// Parse optional dictionary edition JSON string inside trans_result[0].dict.
	if dictStr := strings.TrimSpace(raw.TransResult[0].Dict); dictStr != "" {
		parseBaiduDictPayload(dictStr, entry)
	}
	return entry, nil
}

func parseBaiduDictPayload(dictStr string, entry *RichEntry) {
	var d struct {
		WordResult struct {
			SimpleMeans struct {
				Symbols []struct {
					PhEn  string `json:"ph_en"`
					PhAm  string `json:"ph_am"`
					Parts []struct {
						Part  string   `json:"part"`
						Means []string `json:"means"`
					} `json:"parts"`
				} `json:"symbols"`
			} `json:"simple_means"`
		} `json:"word_result"`
	}
	if err := json.Unmarshal([]byte(dictStr), &d); err != nil {
		return
	}
	if len(d.WordResult.SimpleMeans.Symbols) == 0 {
		return
	}
	sym := d.WordResult.SimpleMeans.Symbols[0]
	if sym.PhEn != "" {
		entry.PhoneticUK = sym.PhEn
	}
	if sym.PhAm != "" {
		entry.PhoneticUS = sym.PhAm
	}
	for _, p := range sym.Parts {
		if len(p.Means) > 0 {
			entry.Definitions = append(entry.Definitions, POSDefinition{
				POS:      strings.TrimSpace(p.Part),
				Meanings: p.Means,
			})
		}
	}
	entry.Source = "百度词典翻译"
}

func baiduLangCode(lang string, allowAuto bool) string {
	switch NormalizeLangCode(lang) {
	case LangZhHans:
		return "zh"
	case LangZhHant:
		return "cht"
	case LangEn:
		return "en"
	case LangJa:
		return "jp"
	case LangKo:
		return "kor"
	case LangFr:
		return "fra"
	case LangDe:
		return "de"
	case LangEs:
		return "spa"
	case LangRu:
		return "ru"
	default:
		if allowAuto {
			return "auto"
		}
		return "zh"
	}
}

func baiduErrorHint(code, msg string) string {
	switch code {
	case "54001":
		return "签名错误，请检查 AppID 与密钥是否正确"
	case "54003":
		return "访问频率受限，请稍后再试"
	case "54004":
		return "账户余额不足"
	case "52001":
		return "请求超时"
	case "58002":
		return "服务当前已关闭，请在百度翻译控制台开启"
	default:
		if msg != "" {
			return msg
		}
		return "接口返回错误"
	}
}
