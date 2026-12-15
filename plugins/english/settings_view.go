package main

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/audio"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/translate"
	"github.com/FluentLauncher/FluentLauncher-plugins/plugins/english/vocab"
	"github.com/FluentLauncher/FluentLauncher-plugins/sdk"
)

const (
	viewIDSettings = "settings"

	stabGeneral   = "general"
	stabTranslate = "translate"
	stabTTS       = "tts"
	stabAI        = "ai"
)

type langCode string

const (
	langZhHans langCode = "zh-Hans"
	langZhHant langCode = "zh-Hant"
	langEn     langCode = "en"
)

func parseSettingsLocale(locale string) langCode {
	low := strings.ToLower(strings.TrimSpace(locale))
	switch {
	case strings.HasPrefix(low, "en"):
		return langEn
	case strings.Contains(low, "hant") || strings.Contains(low, "tw") || strings.Contains(low, "hk") || strings.Contains(low, "mo"):
		return langZhHant
	default:
		return langZhHans
	}
}

type settingsViewSession struct {
	mu         sync.Mutex
	sessionID  string
	tab        string
	closed     bool
	testTab    string
	testTone   string
	testMsg    string
	testBusy   bool
	testCancel context.CancelFunc
}

func (s *settingsViewSession) cancelTestLocked() {
	if s.testCancel != nil {
		s.testCancel()
		s.testCancel = nil
	}
	s.testBusy = false
}

type englishSettingsCopy struct {
	Title        string
	TabGeneral   string
	TabTranslate string
	TabTTS       string
	TabAI        string
	StatusLive   string
	ResetAll     string
	ResetDone    string

	GeneralGroup           string
	EnableFreeDict         string
	EnableFreeDictD        string
	DailyReviewLimit       string
	DailyReviewUnit        string
	EnableScreenSel        string
	EnableScreenSelD       string
	SelectionAutoPopup     string
	SelectionAutoPopupD    string
	VocabSummaryFmt        string
	OpenWorkspace          string
	ImportVocabBtn         string
	ImportVocabDoneFmt     string
	OpenDataDir            string

	TranslateGroup   string
	ProviderLabel    string
	ProviderDesc     string
	OptAuto          string
	OptEdgeFree      string
	OptGoogleGTX     string
	OptBaidu         string
	OptTencent       string
	OptAzure         string
	OptAILLM         string
	OptOff           string
	FreeModeHint     string
	OffModeHint      string
	BaiduID          string
	BaiduIDDesc      string
	BaiduSecret      string
	BaiduSecretDesc  string
	TencentID        string
	TencentIDDesc    string
	TencentSecret    string
	TencentSecretD   string
	AzureKey         string
	AzureKeyDesc     string
	AzureRegion      string
	AzureRegionDesc  string
	AIReadyForTrans  string
	AIMissingForTr   string
	GotoAITab        string
	TestTranslateBtn string
	TestingTranslate string
	TestTranslateOK  string

	TTSGroup           string
	TTSProvider        string
	TTSProviderDesc    string
	TTSOptAuto         string
	TTSOptDashScope    string
	TTSOptOpenAI       string
	TTSOptElevenLabs   string
	TTSOptMiniMax      string
	TTSOptAzure        string
	TTSOptFish         string
	TTSOptSystem       string
	TTSSpeed           string
	TTSSpeedDesc       string
	TTSFreeHint        string
	TTSSystemHint      string
	TTSDashScopeHint   string
	TTSDashScopeURLD   string
	TTSDashScopeModelD string
	TTSDashScopeVoiceD string
	TTSElevenURLD      string
	TTSElevenModelD    string
	TTSElevenVoiceD    string
	TTSMiniMaxURLD     string
	TTSMiniMaxModelD   string
	TTSMiniMaxVoiceD   string
	TTSPresetApplied   string
	TTSBaseURL         string
	TTSBaseURLDesc     string
	TTSFishURLDesc     string
	TTSAPIKey          string
	TTSAPIKeyDesc      string
	TTSModel           string
	TTSModelDesc       string
	TTSVoice           string
	TTSVoiceDesc       string
	TTSAzureVoiceD     string
	TTSFishVoice       string
	TTSFishVoiceDesc   string
	TestTTSBtn         string
	TestingTTS         string
	TestTTSPlayed      string

	AIGroup       string
	AIReadyHint   string
	AIEmptyHint   string
	AIBaseURL     string
	AIBaseURLDesc string
	AIAPIKey      string
	AIAPIKeyDesc  string
	AIModel       string
	AIModelDesc   string
	TestAIBtn     string
	TestingAI     string
	TestAIOK      string
	TestFailedFmt string
}

func getEnglishSettingsCopy(lang langCode) englishSettingsCopy {
	switch lang {
	case langEn:
		return englishSettingsCopy{
			Title:        "English Dictionary Settings",
			TabGeneral:   "General",
			TabTranslate: "Translation",
			TabTTS:       "Speech (TTS)",
			TabAI:        "AI Model",
			StatusLive:   "Changes apply immediately",
			ResetAll:     "Reset Defaults",
			ResetDone:    "Restored default settings",

			GeneralGroup:        "Dictionary, Selection & Review",
			EnableFreeDict:      "Enable Free Dictionary Enrichment",
			EnableFreeDictD:     "Fetch English-English definitions, examples, and MP3 audio without an API key",
			DailyReviewLimit:    "Cards per Review Session",
			DailyReviewUnit:     " words",
			EnableScreenSel:     "Enable Screen Selection Translation",
			EnableScreenSelD:    "Show a compact floating translate badge after selecting text in any window",
			SelectionAutoPopup:  "Auto-Popup Translation Card",
			SelectionAutoPopupD: "Skip the floating badge and open the translation card right after selecting text",
			VocabSummaryFmt:     "Notebook: %d words total · %d due today · Active TTS: %s",
			OpenWorkspace:       "Open Learning Window",
			ImportVocabBtn:      "Import Vocab (CSV/TXT)",
			ImportVocabDoneFmt:  "Imported %d new words (%d updated)",
			OpenDataDir:         "Open Data Folder",

			TranslateGroup:   "Online Translation Engine",
			ProviderLabel:    "Translation Provider",
			ProviderDesc:     "Auto uses free Bing/Google endpoints with zero setup; switch to official APIs or AI LLM as needed",
			OptAuto:          "Auto (Free · Bing -> Google)",
			OptEdgeFree:      "Bing Free Endpoint",
			OptGoogleGTX:     "Google Free Endpoint",
			OptBaidu:         "Baidu Translate API",
			OptTencent:       "Tencent Translate (TMT)",
			OptAzure:         "Azure Translator",
			OptAILLM:         "AI LLM (Uses AI Model tab)",
			OptOff:           "Offline Dictionary Only",
			FreeModeHint:     "Free mode requires no API keys and works out of the box.",
			OffModeHint:      "Online sentence translation is disabled; local offline dictionary lookup remains active.",
			BaiduID:          "Baidu AppID",
			BaiduIDDesc:      "AppID from Baidu Translate Open Platform",
			BaiduSecret:      "Baidu Secret Key",
			BaiduSecretDesc:  "Stored locally in plugin settings only",
			TencentID:        "Tencent SecretId",
			TencentIDDesc:    "Cloud API SecretId with TMT permission",
			TencentSecret:    "Tencent SecretKey",
			TencentSecretD:   "Stored locally in plugin settings only",
			AzureKey:         "Azure Subscription Key",
			AzureKeyDesc:     "Ocp-Apim-Subscription-Key from Azure Translator resource",
			AzureRegion:      "Azure Region",
			AzureRegionDesc:  "Shared with Azure Neural TTS, e.g. eastasia or westus2",
			AIReadyForTrans:  "AI Model is configured (%s) and ready for translation.",
			AIMissingForTr:   "AI Model is not configured yet. Fill Base URL, API Key, and Model on the AI Model tab.",
			GotoAITab:        "Configure AI Model",
			TestTranslateBtn: "Test Translation",
			TestingTranslate: "Testing translation connection…",
			TestTranslateOK:  "Translation OK: %s",

			TTSGroup:           "Pronunciation & Speech Engine",
			TTSProvider:        "TTS Engine",
			TTSProviderDesc:    "Default Auto uses free online audio; switch to Bailian, OpenAI, ElevenLabs, MiniMax, Azure, FishAudio, or offline voice",
			TTSOptAuto:         "Auto (Free Online Audio)",
			TTSOptDashScope:    "Alibaba Bailian / DashScope (Qwen-TTS)",
			TTSOptOpenAI:       "OpenAI Compatible (OpenAI / SiliconFlow / Kokoro)",
			TTSOptElevenLabs:   "ElevenLabs",
			TTSOptMiniMax:      "MiniMax (T2A v2)",
			TTSOptAzure:        "Azure Neural TTS",
			TTSOptFish:         "FishAudio",
			TTSOptSystem:       "Windows System Offline Voice",
			TTSSpeed:           "Playback Speed",
			TTSSpeedDesc:       "0.5x (slow shadowing) to 1.5x (fast)",
			TTSFreeHint:        "Auto mode uses free online pronunciations with automatic local caching.",
			TTSSystemHint:      "Uses built-in Windows SAPI voices completely offline.",
			TTSDashScopeHint:   "Ready out of the box with just your Bailian API Key (DASHSCOPE_API_KEY). Defaults to qwen3-tts-flash + Cherry.",
			TTSDashScopeURLD:   "Optional. Leave blank for Beijing endpoint; international: https://dashscope-intl.aliyuncs.com",
			TTSDashScopeModelD: "Default qwen3-tts-flash (or qwen-tts-latest)",
			TTSDashScopeVoiceD: "Default Cherry (also Ethan, Chelsie, Serena, Dylan, Jada, Sunny)",
			TTSElevenURLD:      "Optional. Leave blank for https://api.elevenlabs.io",
			TTSElevenModelD:    "Default eleven_multilingual_v2 (or eleven_flash_v2_5)",
			TTSElevenVoiceD:    "ElevenLabs Voice ID (default Rachel: 21m00Tcm4TlvDq8ikWAM)",
			TTSMiniMaxURLD:     "Optional. Leave blank for https://api.minimaxi.com",
			TTSMiniMaxModelD:   "Default speech-02-turbo (or speech-02-hd)",
			TTSMiniMaxVoiceD:   "Optional voice_id (defaults to English_expressive_narrator / female-shaonv)",
			TTSPresetApplied:   "Applied %s preset — enter your API Key and click Preview Speech.",
			TTSBaseURL:         "TTS Base URL",
			TTSBaseURLDesc:     "e.g. https://api.openai.com/v1, https://api.siliconflow.cn/v1, or http://127.0.0.1:8880/v1",
			TTSFishURLDesc:     "Optional custom endpoint; leave blank for https://api.fish.audio",
			TTSAPIKey:          "TTS API Key",
			TTSAPIKeyDesc:      "Protected locally with Windows DPAPI encryption",
			TTSModel:           "TTS Model",
			TTSModelDesc:       "e.g. tts-1, gpt-4o-mini-tts, or FunAudioLLM/CosyVoice2-0.5B",
			TTSVoice:           "Voice Name",
			TTSVoiceDesc:       "e.g. alloy, nova, or custom voice ID",
			TTSAzureVoiceD:     "Optional Azure voice name, e.g. en-US-JennyNeural",
			TTSFishVoice:       "FishAudio Reference ID",
			TTSFishVoiceDesc:   "Voice model reference_id from FishAudio",
			TestTTSBtn:         "Preview Speech",
			TestingTTS:         "Synthesizing sample speech…",
			TestTTSPlayed:      "Synthesis OK — playing sample pronunciation…",

			AIGroup:       "OpenAI-Compatible AI LLM",
			AIReadyHint:   "AI configured (%s). Unlocks word mnemonics, synonym comparison, multi-style polish, and AI translation.",
			AIEmptyHint:   "Optional. Configure an OpenAI-compatible endpoint (or local Ollama) to unlock AI mnemonics, polish, and translation.",
			AIBaseURL:     "AI Base URL",
			AIBaseURLDesc: "e.g. https://api.deepseek.com/v1, https://api.siliconflow.cn/v1, or http://127.0.0.1:11434/v1",
			AIAPIKey:      "AI API Key",
			AIAPIKeyDesc:  "Stored locally only; optional for localhost endpoints like Ollama",
			AIModel:       "AI Model Name",
			AIModelDesc:   "e.g. deepseek-chat, gpt-4o-mini, or Qwen/Qwen2.5-7B-Instruct",
			TestAIBtn:     "Test AI Connection",
			TestingAI:     "Testing AI endpoint…",
			TestAIOK:      "AI connection OK (%s): %s",
			TestFailedFmt: "Test failed: %s",
		}
	case langZhHant:
		return englishSettingsCopy{
			Title:        "英語查詞與生詞本設定",
			TabGeneral:   "通用與學習",
			TabTranslate: "線上翻譯",
			TabTTS:       "語音朗讀",
			TabAI:        "AI 大模型",
			StatusLive:   "修改即時生效",
			ResetAll:     "恢復預設值",
			ResetDone:    "已恢復全部預設設定",

			GeneralGroup:        "詞典、劃詞與複習",
			EnableFreeDict:      "啟用 Free Dictionary 例句與發音",
			EnableFreeDictD:     "免 Key 聯網補齊英英釋義、例句與 MP3 發音",
			DailyReviewLimit:    "單次複習展示數量",
			DailyReviewUnit:     " 詞",
			EnableScreenSel:     "啟用螢幕劃詞翻譯",
			EnableScreenSelD:    "在任意視窗拖選或雙擊文字後顯示輕量「譯」浮標，點擊就地彈出翻譯浮窗",
			SelectionAutoPopup:  "劃詞鬆手直接彈出譯窗",
			SelectionAutoPopupD: "跳過「譯」浮標，滑鼠選詞後直接抓取並彈出翻譯浮窗",
			VocabSummaryFmt:     "生詞本共 %d 詞 · 今日待複習 %d 詞 · 當前語音：%s",
			OpenWorkspace:       "開啟英語學習獨立視窗",
			ImportVocabBtn:      "匯入生詞本 (CSV/TXT)",
			ImportVocabDoneFmt:  "已匯入 %d 個新詞（更新 %d 個）",
			OpenDataDir:         "開啟資料目錄",

			TranslateGroup:   "線上翻譯引擎",
			ProviderLabel:    "線上翻譯服務",
			ProviderDesc:     "預設自動免費免設定；填寫金鑰後可切換官方介面或 AI 大模型翻譯",
			OptAuto:          "自動（免費 · Bing 優先，失敗回退 Google）",
			OptEdgeFree:      "Bing 免費介面",
			OptGoogleGTX:     "Google 免費介面",
			OptBaidu:         "百度翻譯 API",
			OptTencent:       "騰訊翻譯 API",
			OptAzure:         "Azure Translator",
			OptAILLM:         "AI 大模型翻譯（複用 AI 頁設定）",
			OptOff:           "關閉（僅離線查詞）",
			FreeModeHint:     "當前為免費免設定模式，無需填寫任何 API 金鑰即可直接使用。",
			OffModeHint:      "已關閉線上翻譯，離線英漢詞典與生詞複習仍正常運作。",
			BaiduID:          "百度翻譯 AppID",
			BaiduIDDesc:      "在百度翻譯開放平台取得的 AppID",
			BaiduSecret:      "百度翻譯金鑰",
			BaiduSecretDesc:  "僅儲存於本機外掛設定",
			TencentID:        "騰訊雲 SecretId",
			TencentIDDesc:    "具備機器翻譯權限的 SecretId",
			TencentSecret:    "騰訊雲 SecretKey",
			TencentSecretD:   "僅儲存於本機外掛設定",
			AzureKey:         "Azure Subscription Key",
			AzureKeyDesc:     "Azure Translator 資源的訂閱金鑰",
			AzureRegion:      "Azure 區域",
			AzureRegionDesc:  "與 Azure 語音共用，例如 eastasia",
			AIReadyForTrans:  "AI 大模型已就緒（%s），可直接用於翻譯。",
			AIMissingForTr:   "尚未設定 AI 大模型，請先前往「AI 大模型」分頁填寫位址、金鑰與模型名。",
			GotoAITab:        "前往設定 AI",
			TestTranslateBtn: "測試翻譯連線",
			TestingTranslate: "正在測試翻譯連線…",
			TestTranslateOK:  "翻譯測試成功：%s",

			TTSGroup:           "發音與語音朗讀引擎 (TTS)",
			TTSProvider:        "語音朗讀引擎",
			TTSProviderDesc:    "預設自動免費朗讀；支援阿里雲百煉、OpenAI 相容、ElevenLabs、MiniMax、Azure、FishAudio 或系統離線語音",
			TTSOptAuto:         "自動（免費線上發音）",
			TTSOptDashScope:    "阿里雲百煉 / DashScope (Qwen-TTS)",
			TTSOptOpenAI:       "OpenAI 相容（OpenAI / 矽基流動 / 本機 Kokoro）",
			TTSOptElevenLabs:   "ElevenLabs",
			TTSOptMiniMax:      "MiniMax (T2A v2)",
			TTSOptAzure:        "Azure 神經語音 (Neural TTS)",
			TTSOptFish:         "FishAudio",
			TTSOptSystem:       "Windows 系統離線語音",
			TTSSpeed:           "朗讀語速",
			TTSSpeedDesc:       "0.5x（慢速跟讀）至 1.5x（快速），預設 1.0x",
			TTSFreeHint:        "自動模式優先使用免費線上詞典與多語種發音，並自動快取至本機。",
			TTSSystemHint:      "完全離線呼叫 Windows 內建 SAPI 語音引擎。",
			TTSDashScopeHint:   "填入阿里雲百煉 API Key 即可直接使用，預設北京節點 qwen3-tts-flash + Cherry 音色。",
			TTSDashScopeURLD:   "可留空（預設北京節點）；國際站填 https://dashscope-intl.aliyuncs.com",
			TTSDashScopeModelD: "預設 qwen3-tts-flash，也可填 qwen-tts-latest",
			TTSDashScopeVoiceD: "預設 Cherry，可選 Ethan / Chelsie / Serena / Dylan / Jada / Sunny",
			TTSElevenURLD:      "可留空，預設 https://api.elevenlabs.io",
			TTSElevenModelD:    "預設 eleven_multilingual_v2（或 eleven_flash_v2_5）",
			TTSElevenVoiceD:    "ElevenLabs Voice ID（預設 Rachel：21m00Tcm4TlvDq8ikWAM）",
			TTSMiniMaxURLD:     "可留空，預設 https://api.minimaxi.com",
			TTSMiniMaxModelD:   "預設 speech-02-turbo（或 speech-02-hd）",
			TTSMiniMaxVoiceD:   "可選音色 ID（預設英文 English_expressive_narrator / 中文 female-shaonv）",
			TTSPresetApplied:   "已套用 %s 預設，填入 API 金鑰即可試聽使用。",
			TTSBaseURL:         "TTS 介面位址",
			TTSBaseURLDesc:     "如 https://api.openai.com/v1、https://api.siliconflow.cn/v1 或 http://127.0.0.1:8880/v1",
			TTSFishURLDesc:     "可留空，預設使用 https://api.fish.audio",
			TTSAPIKey:          "TTS API 金鑰",
			TTSAPIKeyDesc:      "透過 Windows DPAPI 加密儲存於本機",
			TTSModel:           "TTS 模型名",
			TTSModelDesc:       "如 tts-1、gpt-4o-mini-tts 或 FunAudioLLM/CosyVoice2-0.5B",
			TTSVoice:           "音色名稱",
			TTSVoiceDesc:       "如 alloy、nova 或自訂音色 ID",
			TTSAzureVoiceD:     "可選，如 en-US-JennyNeural",
			TTSFishVoice:       "FishAudio Reference ID",
			TTSFishVoiceDesc:   "FishAudio 音色模型的 reference_id",
			TestTTSBtn:         "試聽發音",
			TestingTTS:         "正在呼叫語音介面合成試聽…",
			TestTTSPlayed:      "合成成功，正在播放範例語音…",

			AIGroup:       "OpenAI 相容 AI 大模型",
			AIReadyHint:   "已就緒（%s）。已解鎖詞根助記、近義詞辨析、多風格潤色與 AI 翻譯。",
			AIEmptyHint:   "可選填。支援 DeepSeek、OpenAI、矽基流動或本機 Ollama，填寫後解鎖 AI 詞根助記與多風格潤色。",
			AIBaseURL:     "AI 介面位址 (BaseURL)",
			AIBaseURLDesc: "如 https://api.deepseek.com/v1、https://api.siliconflow.cn/v1 或 http://127.0.0.1:11434/v1",
			AIAPIKey:      "AI API 金鑰",
			AIAPIKeyDesc:  "僅存本機；本機 Ollama 位址可留空",
			AIModel:       "AI 模型名稱",
			AIModelDesc:   "如 deepseek-chat、gpt-4o-mini、Qwen/Qwen2.5-7B-Instruct",
			TestAIBtn:     "測試 AI 連線",
			TestingAI:     "正在測試 AI 介面…",
			TestAIOK:      "AI 連線正常（%s）：%s",
			TestFailedFmt: "測試失敗：%s",
		}
	default:
		return englishSettingsCopy{
			Title:        "英语查词与生词本设置",
			TabGeneral:   "通用与学习",
			TabTranslate: "线上翻译",
			TabTTS:       "语音朗读",
			TabAI:        "AI 大模型",
			StatusLive:   "修改即时生效",
			ResetAll:     "恢复默认设置",
			ResetDone:    "已恢复全部默认设置",

			GeneralGroup:        "词典、划词与复习",
			EnableFreeDict:      "启用 Free Dictionary 例句与发音",
			EnableFreeDictD:     "免 Key 联网补齐英英释义、例句与 MP3 发音",
			DailyReviewLimit:    "单次复习展示数量",
			DailyReviewUnit:     " 词",
			EnableScreenSel:     "启用屏幕划词翻译",
			EnableScreenSelD:    "在任意窗口拖选或双击文字后显示轻量「译」浮标，点击就地弹出翻译浮窗",
			SelectionAutoPopup:  "划词松手直接弹出译窗",
			SelectionAutoPopupD: "跳过「译」浮标，鼠标选词后直接抓取并弹出翻译浮窗",
			VocabSummaryFmt:     "生词本共 %d 词 · 今日待复习 %d 词 · 当前语音：%s",
			OpenWorkspace:       "打开英语学习独立窗口",
			ImportVocabBtn:      "导入生词本 (CSV/TXT)",
			ImportVocabDoneFmt:  "已导入 %d 个新词（更新 %d 个）",
			OpenDataDir:         "打开数据目录",

			TranslateGroup:   "线上翻译引擎",
			ProviderLabel:    "线上翻译服务",
			ProviderDesc:     "默认 auto 免费免配置；填写密钥后可切换官方接口或 AI 大模型翻译",
			OptAuto:          "自动（免费 · Bing 优先，失败回退 Google）",
			OptEdgeFree:      "Bing 免费接口",
			OptGoogleGTX:     "Google 免费接口",
			OptBaidu:         "百度翻译 API",
			OptTencent:       "腾讯翻译 API",
			OptAzure:         "Azure Translator",
			OptAILLM:         "AI 大模型翻译（复用 AI 页配置）",
			OptOff:           "关闭（仅离线查词）",
			FreeModeHint:     "当前为免费免配置模式，无需填写任何 API 密钥即可直接使用。",
			OffModeHint:      "已关闭线上翻译，本地离线英汉词典与生词复习不受影响。",
			BaiduID:          "百度翻译 AppID",
			BaiduIDDesc:      "在百度翻译开放平台获取的 AppID",
			BaiduSecret:      "百度翻译密钥",
			BaiduSecretDesc:  "仅保存在本机插件配置中",
			TencentID:        "腾讯云 SecretId",
			TencentIDDesc:    "拥有机器翻译（TMT）权限的 SecretId",
			TencentSecret:    "腾讯云 SecretKey",
			TencentSecretD:   "仅保存在本机插件配置中",
			AzureKey:         "Azure Subscription Key",
			AzureKeyDesc:     "Azure Translator 资源的订阅密钥",
			AzureRegion:      "Azure 区域",
			AzureRegionDesc:  "与 Azure Neural TTS 共用，如 eastasia",
			AIReadyForTrans:  "AI 大模型已就绪（%s），可直接用于翻译。",
			AIMissingForTr:   "尚未配置 AI 大模型，请先前往「AI 大模型」标签页填写地址、密钥和模型名。",
			GotoAITab:        "前往配置 AI",
			TestTranslateBtn: "测试翻译连接",
			TestingTranslate: "正在测试翻译连接…",
			TestTranslateOK:  "翻译测试成功：%s",

			TTSGroup:           "发音与语音朗读引擎 (TTS)",
			TTSProvider:        "语音朗读引擎",
			TTSProviderDesc:    "默认 auto 免费；支持阿里云百炼、OpenAI 兼容、ElevenLabs、MiniMax、Azure、FishAudio 或系统离线语音",
			TTSOptAuto:         "自动（免费在线发音）",
			TTSOptDashScope:    "阿里云百炼 / DashScope (Qwen-TTS)",
			TTSOptOpenAI:       "OpenAI 兼容（OpenAI / 硅基流动 / 本地 Kokoro）",
			TTSOptElevenLabs:   "ElevenLabs",
			TTSOptMiniMax:      "MiniMax (T2A v2)",
			TTSOptAzure:        "Azure 神经语音 (Neural TTS)",
			TTSOptFish:         "FishAudio",
			TTSOptSystem:       "Windows 系统离线语音",
			TTSSpeed:           "朗读语速",
			TTSSpeedDesc:       "0.5x（慢速跟读）至 1.5x（快速），默认 1.0x",
			TTSFreeHint:        "自动模式优先使用免费在线词典与多语种发音，并自动本地缓存。",
			TTSSystemHint:      "完全离线调用 Windows 内置 SAPI 语音引擎。",
			TTSDashScopeHint:   "填入阿里云百炼 API Key (DASHSCOPE_API_KEY) 即可直接使用，默认北京节点 qwen3-tts-flash + Cherry 音色。",
			TTSDashScopeURLD:   "可留空（默认北京公有云）；国际站可填 https://dashscope-intl.aliyuncs.com",
			TTSDashScopeModelD: "默认 qwen3-tts-flash，也支持 qwen-tts-latest",
			TTSDashScopeVoiceD: "默认 Cherry，可选 Ethan / Chelsie / Serena / Dylan / Jada / Sunny",
			TTSElevenURLD:      "可留空，默认 https://api.elevenlabs.io",
			TTSElevenModelD:    "默认 eleven_multilingual_v2（或 eleven_flash_v2_5）",
			TTSElevenVoiceD:    "ElevenLabs Voice ID（默认 Rachel：21m00Tcm4TlvDq8ikWAM）",
			TTSMiniMaxURLD:     "可留空，默认 https://api.minimaxi.com",
			TTSMiniMaxModelD:   "默认 speech-02-turbo（或 speech-02-hd）",
			TTSMiniMaxVoiceD:   "可选音色 ID（默认英文 English_expressive_narrator / 中文 female-shaonv）",
			TTSPresetApplied:   "已套用 %s 预设，填入 API Key 即可试听使用。",
			TTSBaseURL:         "TTS 接口地址",
			TTSBaseURLDesc:     "如 https://api.openai.com/v1、https://api.siliconflow.cn/v1 或 http://127.0.0.1:8880/v1",
			TTSFishURLDesc:     "可留空，默认使用 https://api.fish.audio",
			TTSAPIKey:          "TTS API 密钥",
			TTSAPIKeyDesc:      "通过 Windows DPAPI 加密保存在本机",
			TTSModel:           "TTS 模型名",
			TTSModelDesc:       "如 tts-1、gpt-4o-mini-tts 或 FunAudioLLM/CosyVoice2-0.5B",
			TTSVoice:           "音色名称",
			TTSVoiceDesc:       "如 alloy、nova 或自定义音色 ID",
			TTSAzureVoiceD:     "可选，如 en-US-JennyNeural",
			TTSFishVoice:       "FishAudio Reference ID",
			TTSFishVoiceDesc:   "FishAudio 音色模型的 reference_id",
			TestTTSBtn:         "试听发音",
			TestingTTS:         "正在调用语音接口合成试听…",
			TestTTSPlayed:      "合成成功，正在播放示例语音…",

			AIGroup:       "OpenAI 兼容 AI 大模型",
			AIReadyHint:   "已就绪（%s）。已解锁词根助记、近义词辨析、多风格润色与 AI 翻译。",
			AIEmptyHint:   "可选配置。支持 DeepSeek、OpenAI、硅基流动或本地 Ollama，填写后解锁 AI 词根助记与多风格润色。",
			AIBaseURL:     "AI 接口地址 (BaseURL)",
			AIBaseURLDesc: "如 https://api.deepseek.com/v1、https://api.siliconflow.cn/v1 或 http://127.0.0.1:11434/v1",
			AIAPIKey:      "AI API 密钥",
			AIAPIKeyDesc:  "仅存本机；本地 Ollama 地址可留空",
			AIModel:       "AI 模型名称",
			AIModelDesc:   "如 deepseek-chat、gpt-4o-mini、Qwen/Qwen2.5-7B-Instruct",
			TestAIBtn:     "测试 AI 连接",
			TestingAI:     "正在测试 AI 接口…",
			TestAIOK:      "AI 连接正常（%s）：%s",
			TestFailedFmt: "测试失败：%s",
		}
	}
}

func (p *englishPlugin) currentSettingsLang() langCode {
	p.mu.RLock()
	loc := p.locale
	host := p.host
	p.mu.RUnlock()
	if loc != "" {
		return parseSettingsLocale(loc)
	}
	if host == nil {
		return langZhHans
	}
	return parseSettingsLocale(host.Configuration().Locale)
}

func (p *englishPlugin) getOrCreateSettingsSession(sessionID string) *settingsViewSession {
	p.settingsViewsMu.Lock()
	defer p.settingsViewsMu.Unlock()
	if p.settingsViews == nil {
		p.settingsViews = make(map[string]*settingsViewSession)
	}
	if s, ok := p.settingsViews[sessionID]; ok {
		return s
	}
	s := &settingsViewSession{
		sessionID: sessionID,
		tab:       stabGeneral,
	}
	p.settingsViews[sessionID] = s
	return s
}

func (p *englishPlugin) findSettingsSession(sessionID string) *settingsViewSession {
	p.settingsViewsMu.Lock()
	defer p.settingsViewsMu.Unlock()
	if p.settingsViews == nil {
		return nil
	}
	return p.settingsViews[sessionID]
}

func (p *englishPlugin) closeSettingsSession(sessionID string) bool {
	p.settingsViewsMu.Lock()
	s := p.settingsViews[sessionID]
	delete(p.settingsViews, sessionID)
	p.settingsViewsMu.Unlock()
	if s == nil {
		return false
	}
	s.mu.Lock()
	s.closed = true
	s.cancelTestLocked()
	s.mu.Unlock()
	return true
}

func (p *englishPlugin) openSettingsView(ctx context.Context, req pluginsdk.ViewOpenRequest) (pluginsdk.ViewModel, error) {
	cfg := p.currentConfig(ctx)
	s := p.getOrCreateSettingsSession(req.SessionID)
	s.mu.Lock()
	s.closed = false
	if tab := strings.TrimSpace(req.Params["tab"]); tab == stabGeneral || tab == stabTranslate || tab == stabTTS || tab == stabAI {
		s.tab = tab
	} else if s.tab == "" {
		s.tab = stabGeneral
	}
	s.mu.Unlock()
	return p.buildSettingsViewModel(s, cfg), nil
}

func (p *englishPlugin) handleSettingsViewEvent(ctx context.Context, ev pluginsdk.ViewEvent) (pluginsdk.ViewEventResult, error) {
	s := p.findSettingsSession(ev.SessionID)
	if s == nil {
		return pluginsdk.ViewEventResult{Close: true}, nil
	}
	cfg := p.currentConfig(ctx)
	cp := getEnglishSettingsCopy(p.currentSettingsLang())

	switch ev.Type {
	case pluginsdk.ViewEventTab:
		s.mu.Lock()
		switch ev.TargetID {
		case stabGeneral, stabTranslate, stabTTS, stabAI:
			s.tab = ev.TargetID
		}
		s.mu.Unlock()
		return pluginsdk.ViewEventResult{View: ptrViewModel(p.buildSettingsViewModel(s, cfg))}, nil

	case pluginsdk.ViewEventChange:
		nextCfg := p.applySettingsControlChange(ctx, cfg, ev.TargetID, ev.Value)
		s.mu.Lock()
		if s.testTab == s.tab {
			s.testMsg = ""
			s.testTone = ""
		}
		s.mu.Unlock()
		return pluginsdk.ViewEventResult{View: ptrViewModel(p.buildSettingsViewModel(s, nextCfg))}, nil

	case pluginsdk.ViewEventAction:
		switch ev.TargetID {
		case "goto_ai":
			s.mu.Lock()
			s.tab = stabAI
			s.mu.Unlock()
		case "open_workspace":
			if host := p.currentHost(); host != nil && host.Supports("view.open", 1) {
				_ = pluginsdk.OpenHostView(ctx, host, viewTabDict, nil, true)
			}
		case "import_vocab":
			p.runImportVocab(ctx, s, cp)
		case "open_data_dir":
			p.mu.RLock()
			dd := p.dataDir
			p.mu.RUnlock()
			if host := p.currentHost(); host != nil && dd != "" && host.Supports("shell.open", 1) {
				_ = host.Call(ctx, "shell.open", map[string]any{"target": dd}, nil)
			}
		case "tts_preset_dashscope":
			cfg = p.applyTTSPreset(ctx, s, cfg, cp, "阿里云百炼", "dashscope", "", "qwen3-tts-flash", "Cherry")
		case "tts_preset_openai":
			cfg = p.applyTTSPreset(ctx, s, cfg, cp, "OpenAI", "openai_compat", "https://api.openai.com/v1", "gpt-4o-mini-tts", "alloy")
		case "tts_preset_siliconflow":
			cfg = p.applyTTSPreset(ctx, s, cfg, cp, "硅基流动", "openai_compat", "https://api.siliconflow.cn/v1", "FunAudioLLM/CosyVoice2-0.5B", "FunAudioLLM/CosyVoice2-0.5B:alex")
		case "tts_preset_elevenlabs":
			cfg = p.applyTTSPreset(ctx, s, cfg, cp, "ElevenLabs", "elevenlabs", "", "eleven_multilingual_v2", "21m00Tcm4TlvDq8ikWAM")
		case "tts_preset_minimax":
			cfg = p.applyTTSPreset(ctx, s, cfg, cp, "MiniMax", "minimax", "", "speech-02-turbo", "English_expressive_narrator")
		case "tts_preset_kokoro":
			cfg = p.applyTTSPreset(ctx, s, cfg, cp, "本地 Kokoro", "openai_compat", "http://127.0.0.1:8880/v1", "kokoro", "af_heart")
		case "ai_preset_dashscope":
			cfg = p.applyAIPreset(ctx, s, cfg, cp, "阿里云百炼", "https://dashscope.aliyuncs.com/compatible-mode/v1", "qwen-plus")
		case "ai_preset_deepseek":
			cfg = p.applyAIPreset(ctx, s, cfg, cp, "DeepSeek", "https://api.deepseek.com/v1", "deepseek-chat")
		case "ai_preset_siliconflow":
			cfg = p.applyAIPreset(ctx, s, cfg, cp, "硅基流动", "https://api.siliconflow.cn/v1", "Qwen/Qwen2.5-7B-Instruct")
		case "ai_preset_openai":
			cfg = p.applyAIPreset(ctx, s, cfg, cp, "OpenAI", "https://api.openai.com/v1", "gpt-4o-mini")
		case "ai_preset_ollama":
			cfg = p.applyAIPreset(ctx, s, cfg, cp, "Ollama", "http://127.0.0.1:11434/v1", "qwen2.5:7b")
		case "test_translate":
			p.startTranslateTest(s, cfg, cp)
		case "test_tts":
			p.runTTSTest(s, cfg, cp)
		case "test_ai":
			p.startAITest(s, cfg, cp)
		case "reset_all":
			cfg = p.resetSettingsToDefault(ctx)
			s.mu.Lock()
			s.cancelTestLocked()
			s.testTab = s.tab
			s.testTone = "success"
			s.testMsg = cp.ResetDone
			s.mu.Unlock()
		}
		return pluginsdk.ViewEventResult{View: ptrViewModel(p.buildSettingsViewModel(s, cfg))}, nil
	}

	return pluginsdk.ViewEventResult{View: ptrViewModel(p.buildSettingsViewModel(s, cfg))}, nil
}

func ptrViewModel(vm pluginsdk.ViewModel) *pluginsdk.ViewModel { return &vm }

func (p *englishPlugin) applySettingsControlChange(ctx context.Context, cfg Config, targetID, value string) Config {
	updates := map[string]any{}

	switch targetID {
	case "enableFreeDict":
		if b, err := strconv.ParseBool(strings.TrimSpace(value)); err == nil {
			cfg.EnableFreeDict = b
			updates["enableFreeDict"] = b
		}
	case "dailyReviewLimit":
		if f, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
			n := int(math.Round(f))
			if n < 5 {
				n = 5
			}
			if n > 50 {
				n = 50
			}
			cfg.DailyReviewLimit = n
			updates["dailyReviewLimit"] = n
		}
	case "enableScreenSelection":
		if b, err := strconv.ParseBool(strings.TrimSpace(value)); err == nil {
			cfg.EnableScreenSelection = b
			updates["enableScreenSelection"] = b
		}
	case "selectionAutoPopup":
		if b, err := strconv.ParseBool(strings.TrimSpace(value)); err == nil {
			cfg.SelectionAutoPopup = b
			updates["selectionAutoPopup"] = b
		}
	case "translateProvider":
		v := strings.ToLower(strings.TrimSpace(value))
		switch v {
		case "auto", "edge_free", "google_gtx", "baidu", "tencent", "azure", "ai_llm", "off":
			cfg.TranslateProvider = v
			updates["translateProvider"] = v
		}
	case "apiKeyId":
		cfg.APIKeyID = strings.TrimSpace(value)
		updates["apiKeyId"] = cfg.APIKeyID
	case "apiKeySecret":
		cfg.APIKeySecret = strings.TrimSpace(value)
		updates["apiKeySecret"] = cfg.APIKeySecret
	case "azureRegion":
		cfg.AzureRegion = strings.TrimSpace(value)
		updates["azureRegion"] = cfg.AzureRegion
	case "ttsProvider":
		v := strings.ToLower(strings.TrimSpace(value))
		switch v {
		case "auto", "dashscope", "openai_compat", "elevenlabs", "minimax", "azure_tts", "fish_audio", "system":
			cfg.TTSProvider = v
			updates["ttsProvider"] = v
		}
	case "ttsBaseURL":
		cfg.TTSBaseURL = strings.TrimSpace(value)
		updates["ttsBaseURL"] = cfg.TTSBaseURL
	case "ttsApiKey":
		cfg.TTSAPIKey = strings.TrimSpace(value)
		updates["ttsApiKey"] = cfg.TTSAPIKey
	case "ttsModel":
		cfg.TTSModel = strings.TrimSpace(value)
		updates["ttsModel"] = cfg.TTSModel
	case "ttsVoice":
		cfg.TTSVoice = strings.TrimSpace(value)
		updates["ttsVoice"] = cfg.TTSVoice
	case "ttsSpeed":
		if f, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
			f = math.Round(f*20) / 20
			if f < 0.5 {
				f = 0.5
			}
			if f > 1.5 {
				f = 1.5
			}
			cfg.TTSSpeed = f
			updates["ttsSpeed"] = f
		}
	case "aiBaseURL":
		cfg.AIBaseURL = strings.TrimSpace(value)
		updates["aiBaseURL"] = cfg.AIBaseURL
	case "aiApiKey":
		cfg.AIAPIKey = strings.TrimSpace(value)
		updates["aiApiKey"] = cfg.AIAPIKey
	case "aiModel":
		cfg.AIModel = strings.TrimSpace(value)
		updates["aiModel"] = cfg.AIModel
	}

	if len(updates) == 0 {
		return cfg
	}
	return p.commitConfigUpdates(ctx, cfg, updates)
}

func (p *englishPlugin) resetSettingsToDefault(ctx context.Context) Config {
	def := defaultConfig()
	return p.commitConfigUpdates(ctx, def, map[string]any{
		"translateProvider":     def.TranslateProvider,
		"apiKeyId":              def.APIKeyID,
		"apiKeySecret":          def.APIKeySecret,
		"azureRegion":           def.AzureRegion,
		"enableFreeDict":        def.EnableFreeDict,
		"dailyReviewLimit":      def.DailyReviewLimit,
		"enableScreenSelection": def.EnableScreenSelection,
		"selectionAutoPopup":    def.SelectionAutoPopup,
		"ttsProvider":           def.TTSProvider,
		"ttsBaseURL":            def.TTSBaseURL,
		"ttsApiKey":             def.TTSAPIKey,
		"ttsModel":              def.TTSModel,
		"ttsVoice":              def.TTSVoice,
		"ttsSpeed":              def.TTSSpeed,
		"aiBaseURL":             def.AIBaseURL,
		"aiApiKey":              def.AIAPIKey,
		"aiModel":               def.AIModel,
	})
}

func (p *englishPlugin) commitConfigUpdates(ctx context.Context, cfg Config, updates map[string]any) Config {
	cfg = cfg.normalized()
	p.mu.Lock()
	p.cfg = cfg
	p.cfgLoaded = true
	host := p.host
	p.mu.Unlock()

	if p.player != nil {
		p.player.Configure(cfg.TTSConfig())
	}
	p.syncScreenSelection(cfg)
	if host != nil {
		useSecrets := host.Supports("secrets.set", 1)
		settingsBatch := make(map[string]any, len(updates))
		for k, v := range updates {
			if useSecrets && (k == "apiKeySecret" || k == "ttsApiKey" || k == "aiApiKey") {
				if str, ok := v.(string); ok {
					_ = pluginsdk.SetSecret(ctx, host, k, str)
					// Clear any legacy plaintext copy in config.json.
					settingsBatch[k] = ""
					continue
				}
			}
			settingsBatch[k] = v
		}
		if host.Supports("settings.set", 1) && len(settingsBatch) > 0 {
			_ = pluginsdk.SetSettings(ctx, host, settingsBatch, true)
		}
	}
	return cfg
}

func (p *englishPlugin) applyTTSPreset(ctx context.Context, s *settingsViewSession, cfg Config, cp englishSettingsCopy, label, provider, baseURL, model, voice string) Config {
	cfg.TTSProvider = provider
	cfg.TTSBaseURL = baseURL
	cfg.TTSModel = model
	cfg.TTSVoice = voice
	next := p.commitConfigUpdates(ctx, cfg, map[string]any{
		"ttsProvider": provider,
		"ttsBaseURL":  baseURL,
		"ttsModel":    model,
		"ttsVoice":    voice,
	})
	s.mu.Lock()
	s.testTab = stabTTS
	s.testTone = "info"
	s.testMsg = fmt.Sprintf(cp.TTSPresetApplied, label)
	s.mu.Unlock()
	return next
}

func (p *englishPlugin) applyAIPreset(ctx context.Context, s *settingsViewSession, cfg Config, cp englishSettingsCopy, label, baseURL, model string) Config {
	cfg.AIBaseURL = baseURL
	cfg.AIModel = model
	next := p.commitConfigUpdates(ctx, cfg, map[string]any{
		"aiBaseURL": baseURL,
		"aiModel":   model,
	})
	s.mu.Lock()
	s.testTab = stabAI
	s.testTone = "info"
	s.testMsg = fmt.Sprintf(cp.TTSPresetApplied, label)
	s.mu.Unlock()
	return next
}

func (p *englishPlugin) runImportVocab(ctx context.Context, s *settingsViewSession, cp englishSettingsCopy) {
	host := p.currentHost()
	if host == nil || !host.Supports("dialogs.open", 1) {
		return
	}
	paths, err := pluginsdk.OpenFileDialog(ctx, host, pluginsdk.OpenDialogOptions{
		Title: cp.ImportVocabBtn,
		Filters: []pluginsdk.FileFilter{
			{Name: "CSV / Text", Extensions: []string{"csv", "txt", "tsv"}},
		},
	})
	if err != nil || len(paths) == 0 {
		return
	}
	added, updated, err := vocab.ImportFile(p.store, paths[0], p.enrichVocabWord)
	s.mu.Lock()
	s.testTab = stabGeneral
	if err != nil {
		s.testTone = "danger"
		s.testMsg = fmt.Sprintf(cp.TestFailedFmt, err.Error())
	} else {
		s.testTone = "success"
		s.testMsg = fmt.Sprintf(cp.ImportVocabDoneFmt, added, updated)
	}
	s.mu.Unlock()
}

func (p *englishPlugin) pushSettingsView(s *settingsViewSession) {
	host := p.currentHost()
	if host == nil || !host.Supports("view.update", 1) {
		return
	}
	cfg := p.currentConfig(context.Background())
	vm := p.buildSettingsViewModel(s, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = pluginsdk.UpdateHostView(ctx, host, s.sessionID, vm)
}

func (p *englishPlugin) startTranslateTest(s *settingsViewSession, cfg Config, cp englishSettingsCopy) {
	s.mu.Lock()
	s.cancelTestLocked()
	tctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	s.testCancel = cancel
	s.testBusy = true
	s.testTab = stabTranslate
	s.testTone = "info"
	s.testMsg = cp.TestingTranslate
	s.mu.Unlock()

	go func() {
		defer cancel()
		tr, err := p.buildTranslator(cfg)
		var msg, tone string
		if err != nil {
			tone = "danger"
			msg = fmt.Sprintf(cp.TestFailedFmt, err.Error())
		} else {
			res, trErr := tr.Translate(tctx, translate.Request{
				Text: "Hello, world!",
				From: "en",
				To:   "zh-Hans",
			})
			if trErr != nil {
				tone = "danger"
				msg = fmt.Sprintf(cp.TestFailedFmt, trErr.Error())
			} else {
				tone = "success"
				msg = fmt.Sprintf(cp.TestTranslateOK, strings.TrimSpace(res.Translation))
			}
		}

		s.mu.Lock()
		stillOpen := !s.closed
		if stillOpen && tctx.Err() != context.Canceled {
			s.testBusy = false
			s.testTab = stabTranslate
			s.testTone = tone
			s.testMsg = msg
		}
		s.mu.Unlock()
		if stillOpen && tctx.Err() != context.Canceled {
			p.pushSettingsView(s)
		}
	}()
}

func (p *englishPlugin) runTTSTest(s *settingsViewSession, cfg Config, cp englishSettingsCopy) {
	if p.player == nil {
		return
	}
	req := audio.SpeakRequest{
		Text:   "Hello! Speech synthesis is working smoothly.",
		Lang:   "en",
		Accent: "us",
		Speed:  cfg.TTSSpeed,
	}
	if cfg.TTSProvider == "auto" || cfg.TTSProvider == "system" {
		p.player.Configure(cfg.TTSConfig())
		err := p.speakAudio(req)
		s.mu.Lock()
		s.testTab = stabTTS
		if err != nil {
			s.testTone = "danger"
			s.testMsg = fmt.Sprintf(cp.TestFailedFmt, err.Error())
		} else {
			s.testTone = "success"
			s.testMsg = cp.TestTTSPlayed
		}
		s.mu.Unlock()
		return
	}

	s.mu.Lock()
	s.cancelTestLocked()
	tctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	s.testCancel = cancel
	s.testBusy = true
	s.testTab = stabTTS
	s.testTone = "info"
	s.testMsg = cp.TestingTTS
	s.mu.Unlock()

	go func() {
		defer cancel()
		err := p.player.TestSpeak(tctx, cfg.TTSConfig(), req)
		var msg, tone string
		if err != nil {
			tone = "danger"
			msg = fmt.Sprintf(cp.TestFailedFmt, err.Error())
		} else {
			tone = "success"
			msg = cp.TestTTSPlayed
		}
		s.mu.Lock()
		stillOpen := !s.closed
		if stillOpen && tctx.Err() != context.Canceled {
			s.testBusy = false
			s.testTab = stabTTS
			s.testTone = tone
			s.testMsg = msg
		}
		s.mu.Unlock()
		if stillOpen && tctx.Err() != context.Canceled {
			p.pushSettingsView(s)
		}
	}()
}

func (p *englishPlugin) startAITest(s *settingsViewSession, cfg Config, cp englishSettingsCopy) {
	s.mu.Lock()
	s.cancelTestLocked()
	tctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	s.testCancel = cancel
	s.testBusy = true
	s.testTab = stabAI
	s.testTone = "info"
	s.testMsg = cp.TestingAI
	s.mu.Unlock()

	go func() {
		defer cancel()
		client := p.buildAIClient(cfg)
		res, err := client.Translate(tctx, translate.Request{
			Text: "Good morning!",
			From: "en",
			To:   "zh-Hans",
		})
		var msg, tone string
		if err != nil {
			tone = "danger"
			msg = fmt.Sprintf(cp.TestFailedFmt, err.Error())
		} else {
			tone = "success"
			msg = fmt.Sprintf(cp.TestAIOK, cfg.AIModel, strings.TrimSpace(res.Translation))
		}

		s.mu.Lock()
		stillOpen := !s.closed
		if stillOpen && tctx.Err() != context.Canceled {
			s.testBusy = false
			s.testTab = stabAI
			s.testTone = tone
			s.testMsg = msg
		}
		s.mu.Unlock()
		if stillOpen && tctx.Err() != context.Canceled {
			p.pushSettingsView(s)
		}
	}()
}

func (p *englishPlugin) buildSettingsViewModel(s *settingsViewSession, cfg Config) pluginsdk.ViewModel {
	cp := getEnglishSettingsCopy(p.currentSettingsLang())
	s.mu.Lock()
	activeTab := s.tab
	testTab := s.testTab
	testTone := s.testTone
	testMsg := s.testMsg
	testBusy := s.testBusy
	s.mu.Unlock()

	if activeTab == "" {
		activeTab = stabGeneral
	}

	tabs := []pluginsdk.ViewTab{
		{ID: stabGeneral, Title: cp.TabGeneral},
		{ID: stabTranslate, Title: cp.TabTranslate},
		{ID: stabTTS, Title: cp.TabTTS},
		{ID: stabAI, Title: cp.TabAI},
	}

	var blocks []pluginsdk.ViewBlock
	switch activeTab {
	case stabGeneral:
		blocks = p.buildGeneralSettingsBlocks(cfg, cp)
	case stabTranslate:
		blocks = p.buildTranslateSettingsBlocks(cfg, cp, testBusy)
	case stabTTS:
		blocks = p.buildTTSSettingsBlocks(cfg, cp)
	case stabAI:
		blocks = p.buildAISettingsBlocks(cfg, cp, testBusy)
	}

	if testMsg != "" && testTab == activeTab {
		tone := testTone
		if tone == "" {
			tone = "info"
		}
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockCallout,
			Tone: tone,
			Text: testMsg,
		})
	}

	return pluginsdk.ViewModel{
		ViewID:     viewIDSettings,
		Title:      cp.Title,
		Layout:     pluginsdk.ViewLayoutCard,
		Detachable: true,
		Tabs:       tabs,
		ActiveTab:  activeTab,
		Blocks:     blocks,
		StatusText: cp.StatusLive,
		FooterActions: []pluginsdk.ViewButton{
			{ID: "reset_all", Title: cp.ResetAll, Tone: "subtle"},
		},
	}
}

func (p *englishPlugin) buildGeneralSettingsBlocks(cfg Config, cp englishSettingsCopy) []pluginsdk.ViewBlock {
	total, due := p.store.Stats(p.now())
	blocks := []pluginsdk.ViewBlock{
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "en_general_grid",
			Title:   cp.GeneralGroup,
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID:          "enableFreeDict",
						Kind:        pluginsdk.ControlSwitch,
						Title:       cp.EnableFreeDict,
						Description: cp.EnableFreeDictD,
						BoolValue:   cfg.EnableFreeDict,
					},
				},
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID:          "dailyReviewLimit",
						Kind:        pluginsdk.ControlSlider,
						Title:       cp.DailyReviewLimit,
						NumberValue: float64(cfg.DailyReviewLimit),
						Min:         pluginsdk.Float64(5),
						Max:         pluginsdk.Float64(50),
						Step:        pluginsdk.Float64(1),
						Unit:        cp.DailyReviewUnit,
					},
				},
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID:          "enableScreenSelection",
						Kind:        pluginsdk.ControlSwitch,
						Title:       cp.EnableScreenSel,
						Description: cp.EnableScreenSelD,
						BoolValue:   cfg.EnableScreenSelection,
					},
				},
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID:          "selectionAutoPopup",
						Kind:        pluginsdk.ControlSwitch,
						Title:       cp.SelectionAutoPopup,
						Description: cp.SelectionAutoPopupD,
						BoolValue:   cfg.SelectionAutoPopup,
						Disabled:    !cfg.EnableScreenSelection,
					},
				},
			},
		},
		{
			Kind: pluginsdk.BlockCallout,
			Tone: "info",
			Text: fmt.Sprintf(cp.VocabSummaryFmt, total, due, p.playerLabel()),
		},
	}

	var quickBtns []pluginsdk.ViewButton
	host := p.currentHost()
	if host == nil || host.Supports("view.open", 1) {
		quickBtns = append(quickBtns, pluginsdk.ViewButton{
			ID:    "open_workspace",
			Title: cp.OpenWorkspace,
			Icon:  "window",
			Tone:  "subtle",
		})
	}
	if host != nil && host.Supports("dialogs.open", 1) {
		quickBtns = append(quickBtns, pluginsdk.ViewButton{
			ID:    "import_vocab",
			Title: cp.ImportVocabBtn,
			Icon:  "download",
			Tone:  "subtle",
		})
	}
	if host != nil && host.Supports("shell.open", 1) {
		quickBtns = append(quickBtns, pluginsdk.ViewButton{
			ID:    "open_data_dir",
			Title: cp.OpenDataDir,
			Icon:  "external",
			Tone:  "subtle",
		})
	}
	if len(quickBtns) > 0 {
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind:    pluginsdk.BlockButtons,
			Buttons: quickBtns,
		})
	}
	return blocks
}

func (p *englishPlugin) buildTranslateSettingsBlocks(cfg Config, cp englishSettingsCopy, testBusy bool) []pluginsdk.ViewBlock {
	children := []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "translateProvider",
				Kind:        pluginsdk.ControlSelect,
				Title:       cp.ProviderLabel,
				Description: cp.ProviderDesc,
				TextValue:   cfg.TranslateProvider,
				Span:        2,
				Options: []pluginsdk.ViewControlOption{
					{Value: "auto", Label: cp.OptAuto},
					{Value: "edge_free", Label: cp.OptEdgeFree},
					{Value: "google_gtx", Label: cp.OptGoogleGTX},
					{Value: "baidu", Label: cp.OptBaidu},
					{Value: "tencent", Label: cp.OptTencent},
					{Value: "azure", Label: cp.OptAzure},
					{Value: "ai_llm", Label: cp.OptAILLM},
					{Value: "off", Label: cp.OptOff},
				},
			},
		},
	}

	var extraBlocks []pluginsdk.ViewBlock
	switch cfg.TranslateProvider {
	case "baidu":
		children = append(children,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "apiKeyId",
					Kind:        pluginsdk.ControlText,
					Title:       cp.BaiduID,
					Description: cp.BaiduIDDesc,
					TextValue:   cfg.APIKeyID,
					Placeholder: "2024...",
					Span:        2,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "apiKeySecret",
					Kind:        pluginsdk.ControlSecret,
					Title:       cp.BaiduSecret,
					Description: cp.BaiduSecretDesc,
					TextValue:   cfg.APIKeySecret,
					Placeholder: "Secret Key",
					Span:        2,
				},
			},
		)
	case "tencent":
		children = append(children,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "apiKeyId",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TencentID,
					Description: cp.TencentIDDesc,
					TextValue:   cfg.APIKeyID,
					Placeholder: "AKID...",
					Span:        2,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "apiKeySecret",
					Kind:        pluginsdk.ControlSecret,
					Title:       cp.TencentSecret,
					Description: cp.TencentSecretD,
					TextValue:   cfg.APIKeySecret,
					Placeholder: "SecretKey",
					Span:        2,
				},
			},
		)
	case "azure":
		children = append(children,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "apiKeySecret",
					Kind:        pluginsdk.ControlSecret,
					Title:       cp.AzureKey,
					Description: cp.AzureKeyDesc,
					TextValue:   cfg.APIKeySecret,
					Placeholder: "Subscription Key",
					Span:        2,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "azureRegion",
					Kind:        pluginsdk.ControlText,
					Title:       cp.AzureRegion,
					Description: cp.AzureRegionDesc,
					TextValue:   cfg.AzureRegion,
					Placeholder: "eastasia",
					Span:        2,
				},
			},
		)
	case "ai_llm":
		client := p.buildAIClient(cfg)
		if client.Configured() {
			extraBlocks = append(extraBlocks, pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockCallout,
				Tone: "success",
				Text: fmt.Sprintf(cp.AIReadyForTrans, cfg.AIModel),
			})
		} else {
			extraBlocks = append(extraBlocks,
				pluginsdk.ViewBlock{
					Kind: pluginsdk.BlockCallout,
					Tone: "warning",
					Text: cp.AIMissingForTr,
				},
				pluginsdk.ViewBlock{
					Kind: pluginsdk.BlockButtons,
					Buttons: []pluginsdk.ViewButton{
						{ID: "goto_ai", Title: cp.GotoAITab, Tone: "primary"},
					},
				},
			)
		}
	case "off":
		extraBlocks = append(extraBlocks, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockCallout,
			Tone: "info",
			Text: cp.OffModeHint,
		})
	default:
		extraBlocks = append(extraBlocks, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockCallout,
			Tone: "info",
			Text: cp.FreeModeHint,
		})
	}

	blocks := []pluginsdk.ViewBlock{
		{
			Kind:     pluginsdk.BlockGrid,
			ID:       "en_translate_grid",
			Title:    cp.TranslateGroup,
			Columns:  2,
			Children: children,
		},
	}
	blocks = append(blocks, extraBlocks...)

	if cfg.TranslateProvider != "off" {
		blocks = append(blocks, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockButtons,
			Buttons: []pluginsdk.ViewButton{
				{ID: "test_translate", Title: cp.TestTranslateBtn, Icon: "check", Tone: "subtle", Disabled: testBusy},
			},
		})
	}
	return blocks
}

func (p *englishPlugin) buildTTSSettingsBlocks(cfg Config, cp englishSettingsCopy) []pluginsdk.ViewBlock {
	children := []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "ttsProvider",
				Kind:        pluginsdk.ControlSelect,
				Title:       cp.TTSProvider,
				Description: cp.TTSProviderDesc,
				TextValue:   cfg.TTSProvider,
				Options: []pluginsdk.ViewControlOption{
					{Value: "auto", Label: cp.TTSOptAuto},
					{Value: "dashscope", Label: cp.TTSOptDashScope},
					{Value: "openai_compat", Label: cp.TTSOptOpenAI},
					{Value: "elevenlabs", Label: cp.TTSOptElevenLabs},
					{Value: "minimax", Label: cp.TTSOptMiniMax},
					{Value: "azure_tts", Label: cp.TTSOptAzure},
					{Value: "fish_audio", Label: cp.TTSOptFish},
					{Value: "system", Label: cp.TTSOptSystem},
				},
			},
		},
		{
			Kind: pluginsdk.BlockControl,
			Control: &pluginsdk.ViewControl{
				ID:          "ttsSpeed",
				Kind:        pluginsdk.ControlSlider,
				Title:       cp.TTSSpeed,
				Description: cp.TTSSpeedDesc,
				NumberValue: cfg.TTSSpeed,
				Min:         pluginsdk.Float64(0.5),
				Max:         pluginsdk.Float64(1.5),
				Step:        pluginsdk.Float64(0.05),
				Unit:        "x",
			},
		},
	}

	var extraBlocks []pluginsdk.ViewBlock
	switch cfg.TTSProvider {
	case "dashscope":
		extraBlocks = append(extraBlocks, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockCallout,
			Tone: "info",
			Text: cp.TTSDashScopeHint,
		})
		children = append(children,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsApiKey",
					Kind:        pluginsdk.ControlSecret,
					Title:       cp.TTSAPIKey,
					Description: cp.TTSAPIKeyDesc,
					TextValue:   cfg.TTSAPIKey,
					Placeholder: "sk-...",
					Span:        2,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsModel",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSModel,
					Description: cp.TTSDashScopeModelD,
					TextValue:   cfg.TTSModel,
					Placeholder: "qwen3-tts-flash",
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsVoice",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSVoice,
					Description: cp.TTSDashScopeVoiceD,
					TextValue:   cfg.TTSVoice,
					Placeholder: "Cherry",
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsBaseURL",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSBaseURL,
					Description: cp.TTSDashScopeURLD,
					TextValue:   cfg.TTSBaseURL,
					Placeholder: "https://dashscope.aliyuncs.com",
					Span:        2,
				},
			},
		)
	case "openai_compat":
		children = append(children,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsBaseURL",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSBaseURL,
					Description: cp.TTSBaseURLDesc,
					TextValue:   cfg.TTSBaseURL,
					Placeholder: "https://api.openai.com/v1",
					Span:        2,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsApiKey",
					Kind:        pluginsdk.ControlSecret,
					Title:       cp.TTSAPIKey,
					Description: cp.TTSAPIKeyDesc,
					TextValue:   cfg.TTSAPIKey,
					Placeholder: "sk-...",
					Span:        2,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsModel",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSModel,
					Description: cp.TTSModelDesc,
					TextValue:   cfg.TTSModel,
					Placeholder: "tts-1",
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsVoice",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSVoice,
					Description: cp.TTSVoiceDesc,
					TextValue:   cfg.TTSVoice,
					Placeholder: "alloy",
				},
			},
		)
	case "elevenlabs":
		children = append(children,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsApiKey",
					Kind:        pluginsdk.ControlSecret,
					Title:       cp.TTSAPIKey,
					Description: cp.TTSAPIKeyDesc,
					TextValue:   cfg.TTSAPIKey,
					Placeholder: "xi-api-key",
					Span:        2,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsModel",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSModel,
					Description: cp.TTSElevenModelD,
					TextValue:   cfg.TTSModel,
					Placeholder: "eleven_multilingual_v2",
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsVoice",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSVoice,
					Description: cp.TTSElevenVoiceD,
					TextValue:   cfg.TTSVoice,
					Placeholder: "21m00Tcm4TlvDq8ikWAM",
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsBaseURL",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSBaseURL,
					Description: cp.TTSElevenURLD,
					TextValue:   cfg.TTSBaseURL,
					Placeholder: "https://api.elevenlabs.io",
					Span:        2,
				},
			},
		)
	case "minimax":
		children = append(children,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsApiKey",
					Kind:        pluginsdk.ControlSecret,
					Title:       cp.TTSAPIKey,
					Description: cp.TTSAPIKeyDesc,
					TextValue:   cfg.TTSAPIKey,
					Placeholder: "MiniMax API Key",
					Span:        2,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsModel",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSModel,
					Description: cp.TTSMiniMaxModelD,
					TextValue:   cfg.TTSModel,
					Placeholder: "speech-02-turbo",
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsVoice",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSVoice,
					Description: cp.TTSMiniMaxVoiceD,
					TextValue:   cfg.TTSVoice,
					Placeholder: "English_expressive_narrator",
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsBaseURL",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSBaseURL,
					Description: cp.TTSMiniMaxURLD,
					TextValue:   cfg.TTSBaseURL,
					Placeholder: "https://api.minimaxi.com",
					Span:        2,
				},
			},
		)
	case "azure_tts":
		children = append(children,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsApiKey",
					Kind:        pluginsdk.ControlSecret,
					Title:       cp.TTSAPIKey,
					Description: cp.TTSAPIKeyDesc,
					TextValue:   cfg.TTSAPIKey,
					Placeholder: "Azure Speech Key",
					Span:        2,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "azureRegion",
					Kind:        pluginsdk.ControlText,
					Title:       cp.AzureRegion,
					Description: cp.AzureRegionDesc,
					TextValue:   cfg.AzureRegion,
					Placeholder: "eastasia",
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsVoice",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSVoice,
					Description: cp.TTSAzureVoiceD,
					TextValue:   cfg.TTSVoice,
					Placeholder: "en-US-JennyNeural",
				},
			},
		)
	case "fish_audio":
		children = append(children,
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsBaseURL",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSBaseURL,
					Description: cp.TTSFishURLDesc,
					TextValue:   cfg.TTSBaseURL,
					Placeholder: "https://api.fish.audio",
					Span:        2,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsApiKey",
					Kind:        pluginsdk.ControlSecret,
					Title:       cp.TTSAPIKey,
					Description: cp.TTSAPIKeyDesc,
					TextValue:   cfg.TTSAPIKey,
					Placeholder: "FishAudio API Key",
					Span:        2,
				},
			},
			pluginsdk.ViewBlock{
				Kind: pluginsdk.BlockControl,
				Control: &pluginsdk.ViewControl{
					ID:          "ttsVoice",
					Kind:        pluginsdk.ControlText,
					Title:       cp.TTSFishVoice,
					Description: cp.TTSFishVoiceDesc,
					TextValue:   cfg.TTSVoice,
					Placeholder: "reference_id",
					Span:        2,
				},
			},
		)
	case "system":
		extraBlocks = append(extraBlocks, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockCallout,
			Tone: "info",
			Text: cp.TTSSystemHint,
		})
	default:
		extraBlocks = append(extraBlocks, pluginsdk.ViewBlock{
			Kind: pluginsdk.BlockCallout,
			Tone: "info",
			Text: cp.TTSFreeHint,
		})
	}

	blocks := []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockButtons,
			Buttons: []pluginsdk.ViewButton{
				{ID: "tts_preset_dashscope", Title: "阿里云百炼", Tone: "subtle"},
				{ID: "tts_preset_openai", Title: "OpenAI", Tone: "subtle"},
				{ID: "tts_preset_siliconflow", Title: "硅基流动", Tone: "subtle"},
				{ID: "tts_preset_elevenlabs", Title: "ElevenLabs", Tone: "subtle"},
				{ID: "tts_preset_minimax", Title: "MiniMax", Tone: "subtle"},
				{ID: "tts_preset_kokoro", Title: "Kokoro", Tone: "subtle"},
			},
		},
		{
			Kind:     pluginsdk.BlockGrid,
			ID:       "en_tts_grid",
			Title:    cp.TTSGroup,
			Columns:  2,
			Children: children,
		},
	}
	blocks = append(blocks, extraBlocks...)
	blocks = append(blocks, pluginsdk.ViewBlock{
		Kind: pluginsdk.BlockButtons,
		Buttons: []pluginsdk.ViewButton{
			{ID: "test_tts", Title: cp.TestTTSBtn, Icon: "volume", Tone: "primary"},
		},
	})
	return blocks
}

func (p *englishPlugin) buildAISettingsBlocks(cfg Config, cp englishSettingsCopy, testBusy bool) []pluginsdk.ViewBlock {
	client := p.buildAIClient(cfg)
	hintTone := "info"
	hintText := cp.AIEmptyHint
	if client.Configured() {
		hintTone = "success"
		hintText = fmt.Sprintf(cp.AIReadyHint, cfg.AIModel)
	}

	return []pluginsdk.ViewBlock{
		{
			Kind: pluginsdk.BlockCallout,
			Tone: hintTone,
			Text: hintText,
		},
		{
			Kind: pluginsdk.BlockButtons,
			Buttons: []pluginsdk.ViewButton{
				{ID: "ai_preset_dashscope", Title: "阿里云百炼", Tone: "subtle"},
				{ID: "ai_preset_deepseek", Title: "DeepSeek", Tone: "subtle"},
				{ID: "ai_preset_siliconflow", Title: "硅基流动", Tone: "subtle"},
				{ID: "ai_preset_openai", Title: "OpenAI", Tone: "subtle"},
				{ID: "ai_preset_ollama", Title: "Ollama", Tone: "subtle"},
			},
		},
		{
			Kind:    pluginsdk.BlockGrid,
			ID:      "en_ai_grid",
			Title:   cp.AIGroup,
			Columns: 2,
			Children: []pluginsdk.ViewBlock{
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID:          "aiBaseURL",
						Kind:        pluginsdk.ControlText,
						Title:       cp.AIBaseURL,
						Description: cp.AIBaseURLDesc,
						TextValue:   cfg.AIBaseURL,
						Placeholder: "https://api.deepseek.com/v1",
						Span:        2,
					},
				},
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID:          "aiApiKey",
						Kind:        pluginsdk.ControlSecret,
						Title:       cp.AIAPIKey,
						Description: cp.AIAPIKeyDesc,
						TextValue:   cfg.AIAPIKey,
						Placeholder: "sk-...",
						Span:        2,
					},
				},
				{
					Kind: pluginsdk.BlockControl,
					Control: &pluginsdk.ViewControl{
						ID:          "aiModel",
						Kind:        pluginsdk.ControlText,
						Title:       cp.AIModel,
						Description: cp.AIModelDesc,
						TextValue:   cfg.AIModel,
						Placeholder: "deepseek-chat",
						Span:        2,
					},
				},
			},
		},
		{
			Kind: pluginsdk.BlockButtons,
			Buttons: []pluginsdk.ViewButton{
				{ID: "test_ai", Title: cp.TestAIBtn, Icon: "check", Tone: "subtle", Disabled: testBusy || !client.Configured()},
			},
		},
	}
}
