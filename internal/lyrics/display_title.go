package lyrics

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"mybilibili/internal/bilibili"
)

// DisplayTitleResult 表示面向听歌展示层从 B 站原始视频标题提取出的精简结果。
type DisplayTitleResult struct {
	Title      string // 精简后的展示标题（必要时附带简短版本标记，如 "(Live)"、"(翻唱)"）
	Artist     string // 识别出的真实歌手（未高置信识别时为空，展示层回退 UP 主）
	VersionTag string // 识别出的高辨识度版本标记
	Confident  bool   // 是否高置信命中明确歌名结构（书名号/直角引号/歌手-歌名/明确歌手前缀）
	Changed    bool   // 精简结果是否与原始标题不同
}

var (
	// 前置分集序号：支持 [P1]、【P02】、[0006]、P03.、P0006.、0006.、001.、01、、(1)、（12）、01 晴天、0006 晴天（4 位仅匹配前导补零或 P 前缀）
	// 故意不匹配普通数字+空格或 4 位年份（避免误伤 "7 Years"、"21 Guns"、"2002年的第一场雪"、"2026.12.05"）。
	reDispLeadingNum = regexp.MustCompile(`(?i)^\s*(?:[\[\(（【]\s*(?:p\d{1,4}|0\d{1,3}|\d{1,3})\s*[\]\)）】]\s*|p\d{1,4}\s*[\.、\-_\s]+\s*|0\d{1,3}\s*[\.、]\s*|\d{1,3}\s*[\.、]\s*|0\d{1,3}\s+)`)

	// 外层全包裹方括号：如 "【周杰伦 - 晴天】"
	reDispWholeBracket = regexp.MustCompile(`^\s*(?:【([^【】]+)】|\[([^\[\]]+)\])\s*$`)

	// 方括号片段：【...】 或 [...]
	reDispBracketSeg = regexp.MustCompile(`【([^】]*)】|\[([^\]]*)\]`)

	// 书名号 / 直角引号候选
	reDispQuoteSeg = regexp.MustCompile(`《([^》]+)》|「([^」]+)」|『([^』]+)』`)

	// 圆括号噪声片段
	reDispParenSeg = regexp.MustCompile(`[\(（]([^()（）]*)[\)）]`)

	// 噪声方括号关键词（画质/音质/搬运/字幕/官方/营销/年份/分集等）
	reDispNoiseBracket = regexp.MustCompile(`(?i)(?:^p?\d{1,3}$|^(?:19|20)\d{2}(?:年)?$|\b(?:4k|8k|2k|1080p|2160p|60fps|120fps|hi-?res|hires|flac|ape|wav|hq|sq|mv|pv|hdr|dolby|official|lyrics?|sub|eng|jp|cn|bgm|ost|op|ed|live|cover|remix|dj|acoustic|unplugged|instrumental|vocaloid|ai|60hz)\b|无损|高音质|高清|超清|蓝光|原画|杜比|全景声|帧|修复|重制|官方|正式版|完整版|纯享|歌词|字幕|中字|中日|中英|双语|翻译|罗马音|假名|现场|演唱会|音乐节|翻唱|弹唱|纯音乐|伴奏|推荐|必听|神曲|催泪|耳机|独家|首发|合集|歌单|单曲循环|循环|华语|粤语|欧美|日语|韩语|怀旧|经典|老歌|新歌|热歌|金曲|搬运|自制|熟肉|生肉|原创|オリジナル|音乐|音频|全网|封神|百听|青春|回忆|开口跪|前奏|建议|佩戴|收藏|分享|下载|音质|画质|版本|纯人声|人声)`)

	// 纯画质/营销/字幕噪声圆括号（不含 Live/翻唱/钢琴版 等版本信息，供兜底模式安全剥离）
	reDispPureJunkParen = regexp.MustCompile(`(?i)^\s*(?:\d{1,3}\s*p|official(?:\s+music)?\s*video|official\s*mv|official\s*audio|music\s*video|lyric(?:\s*video)?|lyrics?|audio|mv|pv|hi-?res|hires|flac|4k|8k|1080p|2160p|60fps|60帧|hdr|完整版?|官方(?:版|mv)?|纯享版?|高清(?:修复)?版?|修复版?|重制版?|极限画质|超清画质|高清画质|高音质|无损(?:音质)?|动态歌词|歌词版?|原版|中字|中文字幕|中日双语|中英双语|双语字幕|含翻译|附歌词|建议佩戴耳机|佩戴耳机|戴上耳机|耳机党福利|开口跪|超好听|催泪|全网最全|高能|完整|纯享|官方).*$`)

	// 噪声圆括号内容（含版本词，仅在提取出独立歌名并由 attachVersionTag 重新保留版本标记时使用）
	reDispNoiseParen = regexp.MustCompile(`(?i)^\s*(?:\d{1,3}\s*p|official(?:\s+music)?\s*video|official\s*mv|official\s*audio|music\s*video|lyric(?:\s*video)?|lyrics?|audio|mv|pv|live(?:\s*ver\.?|\s*版)?|cover|ver\.?|version|remix|acoustic|unplugged|instrumental|off\s*vocal|inst\.?|hi-?res|flac|4k|8k|1080p|2160p|60fps|60帧|hdr|完整版?|官方(?:版|mv)?|纯享版?|高清(?:修复)?版?|修复版?|重制版?|极限画质|超清画质|高清画质|高音质|无损(?:音质)?|动态歌词|歌词版?|现场版?|演唱会(?:现场)?|不插电|翻唱版?|原唱|原版|纯音乐|钢琴(?:版|独奏|翻弹|曲)|吉他(?:版|弹唱)|指弹|小提琴(?:版|独奏)|大提琴(?:版|独奏)|古筝(?:版|独奏)|唢呐版|八音盒|合唱版|对唱版|女声版|男声版|粤语版|国语版|日文版|日语版|英文版|英语版|dj版?|降调版?|升调版?|变速版?|0\.8x|0\.8倍速|slowed|nightcore|伴奏|消音|中字|中文字幕|中日双语|中英双语|双语字幕|含翻译|附歌词|建议佩戴耳机|佩戴耳机|戴上耳机|耳机党福利|开口跪|超好听|催泪|全网最全|高能|完整|纯享|官方).*$`)

	// 载体/专辑上下文片段（如 "电影《不能说的秘密》主题曲"、"新专辑《最伟大的作品》即将发行"）
	reDispContextClause = regexp.MustCompile(`(?i)(?:新专辑|专辑|新专|迷你专辑|概念专辑|ep|电影|影片|大电影|电视剧|网剧|韩剧|日剧|美剧|泰剧|动漫|动画|番剧|新番|国漫|剧场版|游戏|手游|端游|综艺|节目|晚会|巡演|演唱会|小说|漫画|纪录片|音乐剧|舞台剧|广播剧|出自)\s*[《「『][^》」』]+[》」』](?:\s*(?:同名)?(?:主题曲|插曲|片尾曲|片头曲|推广曲|宣传曲|概念曲|印象曲|角色歌|配乐|原声带?|ost|op|ed|即将发行|现已上线|已上线|收录曲))?`)

	// 尾部/行内画质与营销噪声词
	reDispInlineNoise = regexp.MustCompile(`(?i)(?:\b(?:official\s+music\s+video|official\s+audio|official\s+mv|official\s+video|music\s+video|lyric\s+video|4k\s*60fps|2160p|1080p|60fps|120fps|hi-?res|hires|flac|4k|8k)\b|4k\s*60帧|8k\s*60帧|60帧|极限画质|极清画质|超清画质|高清画质|蓝光画质|绝美画质|天花板画质|顶配画质|母带音质|极致音质|臻彩视听|杜比视界|杜比全景声|官方\s*mv|官方正式版|官方版|高清修复版?|超清修复版?|4k\s*修复版?|ai\s*修复版?|无损音质|高音质|完整版|纯享版|动态歌词版?|歌词版|中文字幕|中日双语字幕?|中英双语字幕?|双语字幕|建议佩戴耳机|佩戴耳机效果更佳|戴上耳机效果更佳|附歌词|带歌词|含翻译)`)

	// 紧跟在书名号之前的“非歌名载体”前缀词（避免把《电影名》或《专辑名》误当歌名）
	reDispPseudoQuotePrefix = regexp.MustCompile(`(?i)(?:新专辑|专辑|新专|迷你专辑|概念专辑|ep|电影|影片|大电影|电视剧|网剧|韩剧|日剧|美剧|泰剧|动漫|动画|番剧|新番|国漫|剧场版|游戏|手游|端游|综艺|节目|晚会|巡演|演唱会|小说|漫画|纪录片|音乐剧|舞台剧|广播剧|出自)\s*$`)

	// 明显的营销/整活句式关键词（用来阻止把情绪文案误判为歌手名或歌名）
	reDispPromoPhrase = regexp.MustCompile(`(?:听了.{0,4}年|青春回忆|爷青回|前奏一响|起鸡皮疙瘩|建议佩戴耳机|佩戴耳机|戴上耳机|宇宙级|全网最|百听不厌|单曲循环|循环播放|太好听了|真的好听|直接封神|封神现场|开口跪|热泪盈眶|一听就爱|听哭了|宝藏歌曲|神仙翻唱|神级现场|耳朵怀孕|灵魂暴击|治愈神曲|即将发行|强烈推荐|必听神曲|经典老歌|怀旧金曲|盘点|合集|串烧)`)

	// 非歌手主题词（过滤掉把【自习室白噪音】这类栏目名当歌手名）
	reDispTopicBracket = regexp.MustCompile(`(?i)(?:白噪音|自习|学习|助眠|解压|工作|读书|阅读|运动|健身|跑步|开车|车载|睡前|深夜|失眠|治愈|情感|电台|播客|相声|评书|有声|盘点|合集|串烧|歌单|精选|推荐|排行|榜单|bgm|背景音乐|纯音乐|轻音乐|钢琴曲|作业用|摸鱼|vlog|asmr|教程|教学|扒谱|乐评|解析|reaction|测评)`)

	// 常见无意义分 P 占位名
	reDispGenericPart = regexp.MustCompile(`(?i)^(?:p?\d{1,3}|第?\d{1,3}[集话期p]?|视频\s*\d*|音频\s*\d*|正片|完整版?|纯享版?|上|中|下|前篇|后篇|part\s*\d+)$`)

	// 版本词正则（严格按词边界或明确中文词匹配，避免误伤 Alive / Discover 等英文单词）
	versionTagRules = []struct {
		re  *regexp.Regexp
		tag string
	}{
		{regexp.MustCompile(`(?i)(?:钢琴版|钢琴独奏|钢琴翻弹|钢琴曲|piano\s*(?:ver\.?|version|cover))`), "钢琴版"},
		{regexp.MustCompile(`(?i)(?:吉他弹唱|吉他版|guitar\s*(?:ver\.?|version|cover))`), "吉他版"},
		{regexp.MustCompile(`(?:指弹)`), "指弹"},
		{regexp.MustCompile(`(?:小提琴版|小提琴独奏)`), "小提琴版"},
		{regexp.MustCompile(`(?:大提琴版|大提琴独奏)`), "大提琴版"},
		{regexp.MustCompile(`(?:古筝版|古筝独奏)`), "古筝版"},
		{regexp.MustCompile(`(?:唢呐版)`), "唢呐版"},
		{regexp.MustCompile(`(?:八音盒)`), "八音盒"},
		{regexp.MustCompile(`(?i)(?:不插电|\bunplugged\b|\bacoustic\b)`), "不插电"},
		{regexp.MustCompile(`(?i)(?:纯音乐|\binstrumental\b)`), "纯音乐"},
		{regexp.MustCompile(`(?i)(?:伴奏|\boff\s*vocal\b|\binst\b|\bkaraoke\b|消音)`), "伴奏"},
		{regexp.MustCompile(`(?i)(?:现场版?|演唱会|音乐节|\blive\b|first\s*take)`), "Live"},
		{regexp.MustCompile(`(?i)(?:翻唱|\bcover\b)`), "翻唱"},
		{regexp.MustCompile(`(?:合唱版|对唱版)`), "合唱版"},
		{regexp.MustCompile(`(?:女声版)`), "女声版"},
		{regexp.MustCompile(`(?:男声版)`), "男声版"},
		{regexp.MustCompile(`(?:粤语版)`), "粤语版"},
		{regexp.MustCompile(`(?:国语版)`), "国语版"},
		{regexp.MustCompile(`(?:日文版|日语版)`), "日文版"},
		{regexp.MustCompile(`(?:英文版|英语版)`), "英文版"},
		{regexp.MustCompile(`(?i)(?:dj版|\bdj\b)`), "DJ版"},
		{regexp.MustCompile(`(?i)(?:\bremix\b)`), "Remix"},
		{regexp.MustCompile(`(?i)(?:降调版?|升调版?|变速版?|0\.8x|0\.8倍速|\bslowed\b|\bnightcore\b)`), "变速版"},
	}

	// 不可充当歌手名的通用前缀/修饰词
	nonArtistTokens = map[string]bool{
		"一首": true, "这首": true, "那首": true, "经典": true, "神曲": true, "金曲": true,
		"老歌": true, "新歌": true, "热歌": true, "原唱": true, "演唱": true, "翻唱": true,
		"单曲": true, "歌曲": true, "音乐": true, "主题曲": true, "插曲": true, "片尾曲": true,
		"片头曲": true, "推广曲": true, "宣传曲": true, "概念曲": true, "印象曲": true, "角色歌": true,
		"重温": true, "推荐": true, "必听": true, "年度": true, "最爱": true, "循环": true,
		"高清": true, "超清": true, "无损": true, "官方": true, "纯享": true, "完整版": true,
		"全网": true, "现场": true, "纯音乐": true, "伴奏": true, "mv": true, "pv": true,
		"ost": true, "op": true, "ed": true, "bgm": true, "live": true, "cover": true,
		"翻弹": true, "弹唱": true, "独奏": true, "演奏": true, "合奏": true, "合唱": true,
		"华语": true, "粤语": true, "欧美": true, "日语": true, "韩语": true, "民谣": true,
		"摇滚": true, "流行": true, "国风": true, "古风": true, "说唱": true, "电音": true,
	}

	// 去噪后产生的相邻孤立标点与中文标点前多余空格（如 "，无损音质、同步歌词" -> "， 、同步歌词" -> "，同步歌词"）
	reDispAdjacentSep        = regexp.MustCompile(`([，,、|｜])(?:\s*[，,、|｜])+`)
	reDispSpaceBeforeCJKPunc = regexp.MustCompile(`\s+([，、。！？；：])`)
)

// ParseTrackDisplayTitle 针对一首 B 站 Track（自动兼顾多 P 分集占位名）提取面向展示的精简标题与歌手。
func ParseTrackDisplayTitle(tr bilibili.Track, extraNoise []string) DisplayTitleResult {
	raw := tr.DisplayTitle()
	if tr.TotalPages > 1 && strings.TrimSpace(tr.PartTitle) != "" {
		part := strings.TrimSpace(tr.PartTitle)
		if isGenericPartTitle(part) && strings.TrimSpace(tr.Title) != "" {
			raw = strings.TrimSpace(tr.Title)
		}
	}
	return ParseDisplayTitle(raw, tr.Artist, extraNoise)
}

func isGenericPartTitle(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	return reDispGenericPart.MatchString(s)
}

// ParseDisplayTitle 从 B 站原始视频标题中保守、准确地提取适合听歌界面展示的歌名与歌手。
// 遵循“高置信提取、保留辨识度版本标记、低置信仅去噪不硬猜、绝不返回空串”原则。
func ParseDisplayTitle(rawTitle, uploader string, extraNoise []string) DisplayTitleResult {
	orig := strings.TrimSpace(strings.ReplaceAll(rawTitle, "\u3000", " "))
	if orig == "" {
		return DisplayTitleResult{}
	}
	uploader = strings.TrimSpace(uploader)

	// 1. 预先识别高辨识度版本标签（如 Live / 翻唱 / 钢琴版 / 纯音乐）
	versionTag := detectVersionTag(orig)

	work := orig
	// 若整条标题被单一对【...】或[...]包裹，先解包。
	if m := reDispWholeBracket.FindStringSubmatch(work); len(m) == 3 {
		inner := strings.TrimSpace(m[1])
		if inner == "" {
			inner = strings.TrimSpace(m[2])
		}
		if inner != "" {
			work = inner
		}
	}

	// 2. 去掉自定义噪声词
	for _, custom := range extraNoise {
		if custom = strings.TrimSpace(custom); custom != "" {
			work = strings.ReplaceAll(work, custom, " ")
		}
	}

	// 3. 处理方括号：【4K无损】这类噪声方括号直接剔除；非噪声的短前置方括号（如【周杰伦】晴天）记录为歌手线索。
	var bracketArtistHint string
	var strippedBracketText bool
	bracketStripped := stripDisplayBrackets(work, &bracketArtistHint, &strippedBracketText)
	bracketStripped = strings.TrimSpace(reDispLeadingNum.ReplaceAllString(bracketStripped, ""))
	bracketStripped = normalizeSpaces(bracketStripped)

	// 4. 策略 A：优先从高置信书名号/直角引号（《》/「」/『』）提取歌名
	if res, ok := extractFromQuotes(bracketStripped, orig, uploader, bracketArtistHint, versionTag); ok {
		return finalizeDisplayResult(orig, res)
	}

	// 5. 策略 B：清理噪声圆括号与行内画质/营销词后，识别 “歌手 - 歌名” 等分隔结构
	cleaned := stripNoiseParensAndInline(bracketStripped)
	cleaned = strings.TrimSpace(reDispLeadingNum.ReplaceAllString(cleaned, ""))
	cleaned = trimEdgePunctuation(cleaned)

	if res, ok := extractFromSeparator(cleaned, orig, uploader, bracketArtistHint, versionTag); ok {
		return finalizeDisplayResult(orig, res)
	}

	// 6. 策略 C：有明确前置非噪声方括号歌手线索（如 "【周杰伦】晴天 (4K修复)" 或 "【初音ミク】千本桜"）
	if bracketArtistHint != "" && cleaned != "" && len([]rune(cleaned)) <= 22 && !reDispPromoPhrase.MatchString(cleaned) && !strings.ContainsAny(cleaned, "！？!?，,。") {
		return finalizeDisplayResult(orig, DisplayTitleResult{
			Title:      attachVersionTag(cleaned, versionTag),
			Artist:     bracketArtistHint,
			VersionTag: versionTag,
			Confident:  true,
		})
	}

	// 7. 低置信保守兜底：只去掉确定的噪声方括号与噪声后缀，保留原核心表达，绝不硬猜或乱截断。
	fallback := stripOnlyNoiseForFallback(orig, extraNoise)
	if fallback == "" {
		fallback = orig
	}
	return finalizeDisplayResult(orig, DisplayTitleResult{
		Title:      fallback,
		VersionTag: versionTag,
		Confident:  false,
	})
}

func finalizeDisplayResult(orig string, res DisplayTitleResult) DisplayTitleResult {
	res.Title = normalizeSpaces(stripUnbalancedBrackets(res.Title))
	res.Artist = normalizeSpaces(stripUnbalancedBrackets(res.Artist))
	if res.Title == "" {
		res.Title = orig
		res.Confident = false
	}
	// 若识别出的歌手与歌名完全一样（异常情况），不重复展示歌手
	if res.Artist != "" && strings.EqualFold(res.Artist, res.Title) {
		res.Artist = ""
	}
	res.Changed = res.Title != orig
	return res
}

func detectVersionTag(raw string) string {
	for _, rule := range versionTagRules {
		if rule.re.MatchString(raw) {
			return rule.tag
		}
	}
	return ""
}

func attachVersionTag(title, versionTag string) string {
	title = strings.TrimSpace(title)
	if title == "" || versionTag == "" {
		return title
	}
	lowerTitle := strings.ToLower(title)
	lowerTag := strings.ToLower(versionTag)
	if strings.Contains(lowerTitle, lowerTag) {
		return title
	}
	// 若标题里已经带有同义版本说明（如“现场”“演唱会”对应 Live，“Cover”对应翻唱），不重复拼接
	switch versionTag {
	case "Live":
		if strings.Contains(title, "现场") || strings.Contains(title, "演唱会") || strings.Contains(lowerTitle, "live") {
			return title
		}
	case "翻唱":
		if strings.Contains(title, "翻唱") || strings.Contains(lowerTitle, "cover") || strings.Contains(title, "弹唱") {
			return title
		}
	case "纯音乐":
		if strings.Contains(title, "纯音乐") || strings.Contains(title, "钢琴") || strings.Contains(lowerTitle, "instrumental") {
			return title
		}
	case "钢琴版":
		if strings.Contains(title, "钢琴") || strings.Contains(lowerTitle, "piano") {
			return title
		}
	case "吉他版":
		if strings.Contains(title, "吉他") || strings.Contains(lowerTitle, "guitar") {
			return title
		}
	case "不插电":
		if strings.Contains(lowerTitle, "unplugged") || strings.Contains(lowerTitle, "acoustic") {
			return title
		}
	}
	return title + " (" + versionTag + ")"
}

// stripDisplayBrackets 去除噪声方括号；对非噪声的短前置方括号尝试提取为歌手线索。
func stripDisplayBrackets(s string, artistHint *string, stripped *bool) string {
	matches := reDispBracketSeg.FindAllStringSubmatchIndex(s, -1)
	if len(matches) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for i, loc := range matches {
		b.WriteString(s[last:loc[0]])
		inner := ""
		if loc[2] >= 0 && loc[3] >= 0 {
			inner = s[loc[2]:loc[3]]
		} else if loc[4] >= 0 && loc[5] >= 0 {
			inner = s[loc[4]:loc[5]]
		}
		inner = strings.TrimSpace(inner)
		if inner == "" || reDispNoiseBracket.MatchString(inner) || reDispPromoPhrase.MatchString(inner) {
			b.WriteByte(' ')
			*stripped = true
		} else if i == 0 && strings.TrimSpace(s[:loc[0]]) == "" && isPlausibleArtistCandidate(inner) && !reDispTopicBracket.MatchString(inner) {
			// 前置短非噪声方括号（如 【周杰伦】晴天 / 【初音ミク】千本桜）
			*artistHint = inner
			b.WriteByte(' ')
			*stripped = true
		} else {
			// 保留可能有意义的主题方括号，交给后续策略或兜底决定
			b.WriteString(s[loc[0]:loc[1]])
		}
		last = loc[1]
	}
	b.WriteString(s[last:])
	return b.String()
}

// stripOnlyNoiseForFallback 面向低置信非歌名标题：仅剥离确定的画质/宣传噪声方括号与纯噪声圆括号，
// 绝不删除（Live 版）/（翻唱）/【自习室白噪音】等有效区分信息。
func stripOnlyNoiseForFallback(orig string, extraNoise []string) string {
	s := orig
	for _, custom := range extraNoise {
		if custom = strings.TrimSpace(custom); custom != "" {
			s = strings.ReplaceAll(s, custom, " ")
		}
	}
	s = reDispBracketSeg.ReplaceAllStringFunc(s, func(seg string) string {
		inner := strings.Trim(seg, "【】[] ")
		if inner == "" || reDispNoiseBracket.MatchString(inner) {
			return " "
		}
		return seg
	})
	s = strings.TrimSpace(reDispLeadingNum.ReplaceAllString(s, ""))
	s = reDispParenSeg.ReplaceAllStringFunc(s, func(seg string) string {
		inner := strings.Trim(seg, "()（） ")
		if inner == "" || reDispPureJunkParen.MatchString(inner) {
			return " "
		}
		return seg
	})
	s = reDispInlineNoise.ReplaceAllString(s, " ")
	s = cleanResidualPunct(s)
	s = stripUnbalancedBrackets(s)
	return trimEdgePunctuation(s)
}

func extractFromQuotes(work, orig, uploader, bracketArtistHint, versionTag string) (DisplayTitleResult, bool) {
	locs := reDispQuoteSeg.FindAllStringSubmatchIndex(work, -1)
	if len(locs) == 0 {
		return DisplayTitleResult{}, false
	}

	for _, loc := range locs {
		inner := ""
		for g := 2; g+1 < len(loc); g += 2 {
			if loc[g] >= 0 && loc[g+1] >= 0 {
				inner = work[loc[g]:loc[g+1]]
				break
			}
		}
		inner = strings.TrimSpace(inner)
		if inner == "" || len([]rune(inner)) > 36 {
			continue
		}
		if reDispNoiseBracket.MatchString(inner) && len([]rune(inner)) <= 8 {
			continue
		}

		prefix := work[:loc[0]]
		suffix := work[loc[1]:]

		// 过滤电影/动漫/专辑等载体引用（除非紧接“同名”，如“电影《不能说的秘密》同名主题曲”）
		if reDispPseudoQuotePrefix.MatchString(strings.TrimSpace(prefix)) && !strings.HasPrefix(strings.TrimSpace(suffix), "同名") {
			continue
		}

		song := stripNoiseParensAndInline(inner)
		song = trimEdgePunctuation(song)
		if song == "" {
			continue
		}

		// 歌手提取顺序：引号前正文 -> 前置非噪声方括号（如 【王睿卓x林晨阳】《茶花开了》）-> 引号后正文
		artist := extractArtistNearQuote(prefix, true, uploader)
		if artist == "" {
			artist = bracketArtistHint
		}
		if artist == "" {
			artist = extractArtistNearQuote(suffix, false, uploader)
		}

		return DisplayTitleResult{
			Title:      attachVersionTag(song, versionTag),
			Artist:     artist,
			VersionTag: versionTag,
			Confident:  true,
		}, true
	}
	return DisplayTitleResult{}, false
}

func extractArtistNearQuote(side string, beforeQuote bool, uploader string) string {
	s := stripNoiseParensAndInline(side)
	// 去除尚未剥离的残留方括号（例如非前置或非噪声标签）
	s = reDispBracketSeg.ReplaceAllString(s, " ")
	s = normalizeSpaces(s)
	if s == "" {
		return ""
	}

	// 按句读与常见分隔符切片：在引号前取最靠近引号的末段，在引号后取最靠近引号的首段
	parts := splitByClauseDelimiters(s)
	if len(parts) == 0 {
		return ""
	}
	if beforeQuote {
		for i := len(parts) - 1; i >= 0; i-- {
			cand := pickCandidateFromClause(parts[i], true, uploader)
			if cand != "" {
				return cand
			}
		}
		return ""
	}
	for i := 0; i < len(parts); i++ {
		cand := pickCandidateFromClause(parts[i], false, uploader)
		if cand != "" {
			return cand
		}
		// 引号后第一段若是年份/现场/噪声词，可继续看下一段；但若已是长宣传句则停止
		if len([]rune(parts[i])) > 12 {
			break
		}
	}
	return ""
}

func pickCandidateFromClause(clause string, beforeQuote bool, uploader string) string {
	c := trimEdgePunctuation(clause)
	if c == "" {
		return ""
	}
	// 引号后常见如 "陈奕迅 2003红馆现场" 或 "DAOKO × 米津玄师 2017"，取顶层（非括号内）年份/噪声之前的部分
	if !beforeQuote {
		if idx := findTopLevelIndex(c, reDispYearOrTailMarker); idx != nil && idx[0] > 0 {
			c = trimEdgePunctuation(c[:idx[0]])
		}
	}
	// 先整段判断（支持带空格的英文/组合歌手，如 "DAOKO × 米津玄师"、"Taylor Swift"、"Linkin Park"）
	if isPlausibleArtistCandidate(c) {
		return c
	}
	// 若整段包含空白分隔（如 "听了十年 周杰伦" 或 "陈奕迅 现场版"），再看最贴近引号的短片段
	fields := strings.Fields(c)
	if len(fields) >= 2 {
		if beforeQuote {
			// 尝试最后 1~2 词（覆盖英文名+姓，如 "Taylor Swift"）
			if len(fields) >= 2 && isASCIIPhrase(fields[len(fields)-2]+" "+fields[len(fields)-1]) {
				pair := fields[len(fields)-2] + " " + fields[len(fields)-1]
				if isPlausibleArtistCandidate(pair) {
					return pair
				}
			}
			last := trimEdgePunctuation(fields[len(fields)-1])
			if isPlausibleArtistCandidate(last) {
				return last
			}
		} else {
			if len(fields) >= 2 && isASCIIPhrase(fields[0]+" "+fields[1]) {
				pair := fields[0] + " " + fields[1]
				if isPlausibleArtistCandidate(pair) {
					return pair
				}
			}
			first := trimEdgePunctuation(fields[0])
			if isPlausibleArtistCandidate(first) {
				return first
			}
		}
	}
	if uploader != "" && strings.Contains(strings.ToLower(c), strings.ToLower(uploader)) && len([]rune(uploader)) <= 14 {
		return uploader
	}
	return ""
}

var reDispYearOrTailMarker = regexp.MustCompile(`(?i)(?:\s+(?:19|20)\d{2}|\s+(?:现场|演唱会|音乐节|翻唱|live|cover|mv|pv|ver|version|完整|纯享|高清|无损|歌词|中字|双语|新专辑|专辑|修复版))`)

var reDispMediaPrefix = regexp.MustCompile(`(?i)^(?:mv|pv|ost|bgm|live|cover|official|remix|dj)(?:[\s_\-]|[\p{Han}])`)

func splitByClauseDelimiters(s string) []string {
	// 先把带空格的连字符（" - " / " -" / "- "）归一化为全角破折号分隔，同时保留紧密连字符艺人名（如 A-Lin、G-Dragon、Ne-Yo）
	s = strings.ReplaceAll(s, " - ", " — ")
	s = strings.ReplaceAll(s, " -", " — ")
	s = strings.ReplaceAll(s, "- ", " — ")
	var parts []string
	start := 0
	for i, r := range s {
		switch r {
		case '！', '!', '？', '?', '，', ',', '。', '｜', '|', '：', ':', '—', '–', ';', '；', '\'', '"', '“', '”', '‘', '’':
			if seg := strings.TrimSpace(s[start:i]); seg != "" {
				parts = append(parts, seg)
			}
			start = i + len(string(r))
		}
	}
	if seg := strings.TrimSpace(s[start:]); seg != "" {
		parts = append(parts, seg)
	}
	return parts
}

func isPlausibleArtistCandidate(s string) bool {
	s = trimEdgePunctuation(s)
	if s == "" {
		return false
	}
	runes := []rune(s)
	if len(runes) < 1 || len(runes) > 18 {
		return false
	}
	// 纯数字或年份不是歌手名（除非明确如 2NE1 含字母）
	allDigits := true
	for _, r := range runes {
		if !unicode.IsDigit(r) && r != '.' && r != '-' && r != ' ' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return false
	}
	if reDispPromoPhrase.MatchString(s) || reDispTopicBracket.MatchString(s) {
		return false
	}
	if strings.ContainsAny(s, "！？!?，,。；;《》「」『』【】[]()（）'\"“”‘’") {
		return false
	}
	if strings.Contains(s, " -") || strings.Contains(s, "- ") {
		return false
	}
	lower := strings.ToLower(s)
	if nonArtistTokens[lower] {
		return false
	}
	// 含有明显汉语动词/感叹口语短语，或画质/演唱会/宣发词，绝非歌手名
	if reDispMediaPrefix.MatchString(s) {
		return false
	}
	for _, bad := range []string{"听了", "感受", "让你", "瞬间", "居然", "真的", "简直", "为什么", "如何", "怎么", "一定要", "值得", "绝了", "哭了", "爱了", "神级", "超燃", "高燃", "催泪", "必看", "必听", "当年", "曾经", "记得", "谁懂", "有没有", "画质", "音质", "修复", "全程", "全场", "演唱会", "专场", "巡演", "音乐节", "第一场", "第二场", "上半场", "下半场", "嘉年华", "红馆", "的精彩", "精选", "无损", "纯享", "完整", "上线", "发布", "首发", "首播", "公开", "来袭", "倾情", "献唱", "重磅", "惊喜", "来了", "来啦", "宣传", "预告", "花絮", "片段", "切片", "字幕", "歌词", "试听"} {
		if strings.Contains(s, bad) {
			return false
		}
	}
	// 语气助词结尾（如 "温暖上线啦"、"太好听呀"）属于文案而非歌手名
	for _, modal := range []string{"啦", "呀", "咯", "喔", "哦", "呐", "嘛"} {
		if strings.HasSuffix(s, modal) && len([]rune(s)) >= 3 {
			return false
		}
	}
	// 防止重复前缀粘连（如 "Beyond Beyond的精彩" 或 "周杰伦 周杰伦演唱会"）
	if fields := strings.Fields(s); len(fields) >= 2 {
		f0 := strings.ToLower(fields[0])
		f1 := strings.ToLower(fields[1])
		if len([]rune(f0)) >= 2 && (f0 == f1 || strings.HasPrefix(f1, f0)) {
			return false
		}
	}
	// 明显是曲目体裁名而非歌手名（如“克罗地亚狂想曲”“月光奏鸣曲”）
	for _, pieceSuffix := range []string{"狂想曲", "奏鸣曲", "协奏曲", "进行曲", "圆舞曲", "交响曲", "幻想曲", "前奏曲", "练习曲", "小夜曲", "安魂曲", "序曲", "组曲"} {
		if strings.HasSuffix(s, pieceSuffix) {
			return false
		}
	}
	// 纯中文无连接符且长度超过 8 字，大概率是歌词金句/短句而非歌手名（允许合作拼接如 "周杰伦 × 费玉清" / "林俊杰、蔡卓妍"）
	if !strings.ContainsAny(s, "&×xX/、·+") && isMostlyCJK(s) && len(runes) > 8 {
		return false
	}
	return true
}

func stripNoiseParensAndInline(s string) string {
	s = reDispParenSeg.ReplaceAllStringFunc(s, func(seg string) string {
		inner := strings.Trim(seg, "()（） ")
		if inner == "" || reDispNoiseParen.MatchString(inner) || reDispPromoPhrase.MatchString(inner) {
			return " "
		}
		return seg
	})
	s = reDispInlineNoise.ReplaceAllString(s, " ")
	s = cleanResidualPunct(s)
	return stripUnbalancedBrackets(s)
}

func extractFromSeparator(cleaned, orig, uploader, bracketArtistHint, versionTag string) (DisplayTitleResult, bool) {
	parts := splitTitleBySeparator(cleaned)
	if len(parts) < 2 {
		return DisplayTitleResult{}, false
	}

	// 过滤纯噪声段和长营销段（先剥离载体引用与尾部 MV/专辑宣传再判定，避免误伤有效歌名段）
	valid := make([]string, 0, len(parts))
	for _, p := range parts {
		p = reDispContextClause.ReplaceAllString(p, " ")
		p = trimTrailingTailNoise(stripNoiseParensAndInline(p))
		p = trimEdgePunctuation(p)
		if p == "" {
			continue
		}
		if isPureNoiseSegment(p) || reDispPromoPhrase.MatchString(p) {
			continue
		}
		valid = append(valid, p)
	}
	if len(valid) == 0 {
		return DisplayTitleResult{}, false
	}
	if len(valid) == 1 {
		song := valid[0]
		if len([]rune(song)) <= 28 {
			return DisplayTitleResult{
				Title:      attachVersionTag(song, versionTag),
				Artist:     bracketArtistHint,
				VersionTag: versionTag,
				Confident:  true,
			}, true
		}
		return DisplayTitleResult{}, false
	}

	left, right := valid[0], valid[1]
	// 如果两端都很长且像整句文案，放弃拆分
	if len([]rune(left)) > 26 && len([]rune(right)) > 26 {
		return DisplayTitleResult{}, false
	}

	// 判断左右哪边是歌手、哪边是歌名；
	// 当两端均为短中文且无 UP 主佐证时，B 站同时大量存在“歌手 - 歌名”与“歌名 - 歌手”（如多 P 合集的“爱错 - 王力宏”），
	// 为彻底杜绝把歌手名错当歌名显示，保留干净的 “left - right” 组合（去掉全部噪声标签，已极简且永不错位）。
	artist, song, certain := decideArtistAndSong(left, right, uploader)
	if !certain {
		// 若原题本身已经非常干净（如 "王力宏 - 爱错 Live"、"爱错 - 王力宏"），不要把原有 "Live" 改写成 "(Live)"
		if orig == cleaned && !reDispNoiseParen.MatchString(orig) {
			return DisplayTitleResult{
				Title:      orig,
				Artist:     bracketArtistHint,
				VersionTag: versionTag,
				Confident:  false,
			}, true
		}
		combined := left + " - " + right
		return DisplayTitleResult{
			Title:      attachVersionTag(combined, versionTag),
			Artist:     bracketArtistHint,
			VersionTag: versionTag,
			Confident:  true,
		}, true
	}
	if song == "" {
		return DisplayTitleResult{}, false
	}
	if artist == "" {
		artist = bracketArtistHint
	}
	return DisplayTitleResult{
		Title:      attachVersionTag(song, versionTag),
		Artist:     artist,
		VersionTag: versionTag,
		Confident:  true,
	}, true
}

// splitTitleBySeparator 按高优先级分隔符在括号外（顶层）拆分标题，
// 严格保护英文连字符词（如 Anti-Hero、Self-Control）及括号内的短语（避免切出未闭合左括号）。
func splitTitleBySeparator(s string) []string {
	// 1. 先尝试带空格或明确宽分隔符（仅在括号深度为 0 处切分）
	for _, sep := range []string{" - ", " — ", " – ", " ｜ ", " | ", "｜", "|", " / "} {
		if parts := splitTopLevel(s, sep); len(parts) >= 2 {
			return parts
		}
	}

	// 2. 再尝试紧凑连字符（- / — / –），同样限定在括号外，且仅在连字符至少一侧为非 ASCII 字母数字时拆分，
	// 避免误拆 "Anti-Hero"、"Step-by-Step"、"B-Side"、"Hi-Res"。
	runes := []rune(s)
	depth := 0
	for i, r := range runes {
		if isOpenBracket(r) {
			depth++
			continue
		}
		if isCloseBracket(r) {
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth > 0 {
			continue
		}
		if r != '-' && r != '—' && r != '–' {
			continue
		}
		if i == 0 || i == len(runes)-1 {
			continue
		}
		prev := runes[i-1]
		next := runes[i+1]
		if r == '-' && isASCIILetterOrDigit(prev) && isASCIILetterOrDigit(next) {
			continue
		}
		left := strings.TrimSpace(string(runes[:i]))
		right := strings.TrimSpace(string(runes[i+1:]))
		if left != "" && right != "" {
			return []string{left, right}
		}
	}
	return nil
}

func isOpenBracket(r rune) bool {
	switch r {
	case '(', '（', '[', '【', '《', '「', '『':
		return true
	}
	return false
}

func isCloseBracket(r rune) bool {
	switch r {
	case ')', '）', ']', '】', '》', '」', '』':
		return true
	}
	return false
}

func splitTopLevel(s, sep string) []string {
	if !strings.Contains(s, sep) {
		return nil
	}
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(s); {
		if depth == 0 && strings.HasPrefix(s[i:], sep) {
			if item := strings.TrimSpace(s[start:i]); item != "" {
				out = append(out, item)
			}
			i += len(sep)
			start = i
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if isOpenBracket(r) {
			depth++
		} else if isCloseBracket(r) && depth > 0 {
			depth--
		}
		i += sz
	}
	if item := strings.TrimSpace(s[start:]); item != "" {
		out = append(out, item)
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// findTopLevelIndex 返回正则在括号深度为 0（顶层）处的首个匹配区间，
// 防止尾噪截断从括号内部腰斩留下未闭合左括号。
func findTopLevelIndex(s string, re *regexp.Regexp) []int {
	locs := re.FindAllStringIndex(s, -1)
	if len(locs) == 0 {
		return nil
	}
	depth := 0
	pos := 0
	for _, loc := range locs {
		for pos < loc[0] {
			r, sz := utf8.DecodeRuneInString(s[pos:])
			if isOpenBracket(r) {
				depth++
			} else if isCloseBracket(r) && depth > 0 {
				depth--
			}
			pos += sz
		}
		if depth == 0 {
			return loc
		}
	}
	return nil
}

func decideArtistAndSong(left, right, uploader string) (artist, song string, certain bool) {
	if left == "" {
		return "", right, true
	}
	if right == "" {
		return "", left, true
	}

	// 1. 优先用 UP 主名称佐证（官方号/歌手本人投稿）——方向 100% 确定
	if uploader != "" && len([]rune(uploader)) >= 2 {
		lowUp := strings.ToLower(uploader)
		lowL := strings.ToLower(left)
		lowR := strings.ToLower(right)
		leftHit := lowL == lowUp || (len([]rune(left)) >= 2 && strings.Contains(lowUp, lowL))
		rightHit := lowR == lowUp || (len([]rune(right)) >= 2 && strings.Contains(lowUp, lowR))
		if leftHit && !rightHit && isPlausibleArtistCandidate(left) {
			return left, right, true
		}
		if rightHit && !leftHit && isPlausibleArtistCandidate(right) {
			return right, left, true
		}
	}

	// 2. 若一侧显然不是歌手（例如古典曲体裁后缀“克罗地亚狂想曲”或超长歌名），另一侧若是合法歌手则方向确定
	leftArtistOK := isPlausibleArtistCandidate(left)
	rightArtistOK := isPlausibleArtistCandidate(right)
	if leftArtistOK && !rightArtistOK {
		return left, right, true
	}
	if rightArtistOK && !leftArtistOK {
		return right, left, true
	}

	// 3. 合作艺人连接符（如 "DAOKO × 米津玄师"、"周杰伦 & 费玉清"）所在侧为歌手
	leftCollab := strings.ContainsAny(left, "×&、")
	rightCollab := strings.ContainsAny(right, "×&、")
	if leftCollab && !rightCollab && leftArtistOK {
		return left, right, true
	}
	if rightCollab && !leftCollab && rightArtistOK {
		return right, left, true
	}

	// 4. 欧美/日文常见 “Artist - EnglishSong”：当右侧为纯 ASCII 歌名（如 "Queen - Bohemian Rhapsody"、"米津玄师 - Lemon"），
	// 且左侧为合法歌手时，方向高度稳定。
	if leftArtistOK && isASCIIPhrase(right) && hasASCIILetter(right) {
		return left, right, true
	}

	// 5. 其余双短中文 “A - B”（如 "爱错 - 王力宏"、"陈奕迅 - 十年"）：
	// 无强方向证据时保持 “A - B” 不拆开，避免将歌手名误当歌名展示。
	return "", "", false
}

func hasASCIILetter(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return true
		}
	}
	return false
}

func trimTrailingTailNoise(s string) string {
	s = strings.TrimSpace(s)
	if idx := findTopLevelIndex(s, reDispYearOrTailMarker); idx != nil && idx[0] > 0 {
		prefix := trimEdgePunctuation(s[:idx[0]])
		if prefix != "" {
			return stripUnbalancedBrackets(prefix)
		}
	}
	return trimEdgePunctuation(stripUnbalancedBrackets(s))
}

func isPureNoiseSegment(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return true
	}
	if nonArtistTokens[strings.ToLower(s)] {
		return true
	}
	if reDispNoiseParen.MatchString(s) {
		return true
	}
	return false
}

func isASCIIPhrase(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

func isASCIILetterOrDigit(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func isMostlyCJK(s string) bool {
	total, cjk := 0, 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		total++
		if unicode.In(r, unicode.Han) {
			cjk++
		}
	}
	return total > 0 && cjk*2 >= total
}

func cleanResidualPunct(s string) string {
	s = normalizeSpaces(s)
	s = cleanBracketInteriors(s)
	s = reDispAdjacentSep.ReplaceAllString(s, "$1")
	s = reDispSpaceBeforeCJKPunc.ReplaceAllString(s, "$1")
	return normalizeSpaces(s)
}

// cleanBracketInteriors 清理行内去噪后残留在成对括号内部的首尾空格与孤立分隔符，并移除空括号。
func cleanBracketInteriors(s string) string {
	cleanSeg := func(seg string) string {
		runes := []rune(seg)
		if len(runes) < 2 {
			return seg
		}
		open, closeBr := runes[0], runes[len(runes)-1]
		inner := trimEdgePunctuation(string(runes[1 : len(runes)-1]))
		if inner == "" {
			return " "
		}
		return string(open) + inner + string(closeBr)
	}
	s = reDispParenSeg.ReplaceAllStringFunc(s, cleanSeg)
	s = reDispBracketSeg.ReplaceAllStringFunc(s, cleanSeg)
	return s
}

func bracketsMatch(open, closeBr rune) bool {
	switch open {
	case '(', '（':
		return closeBr == ')' || closeBr == '）'
	case '[':
		return closeBr == ']'
	case '【':
		return closeBr == '】'
	}
	return false
}

// stripUnbalancedBrackets 清理残留的未闭合左括号（( / （ / [ / 【）及孤立右括号，
// 当未闭合左括号前面已有有效主标题时裁去残缺尾段；若位于串首则仅移除孤立括号字符，绝不返回空串。
func stripUnbalancedBrackets(s string) string {
	if !strings.ContainsAny(s, "()（）[]【】") {
		return s
	}
	runes := []rune(s)
	type stackEntry struct {
		idx int
		ch  rune
	}
	var stack []stackEntry
	drop := make([]bool, len(runes))

	for i, r := range runes {
		switch r {
		case '(', '（', '[', '【':
			stack = append(stack, stackEntry{idx: i, ch: r})
		case ')', '）', ']', '】':
			match := -1
			for k := len(stack) - 1; k >= 0; k-- {
				if bracketsMatch(stack[k].ch, r) {
					match = k
					break
				}
			}
			if match >= 0 {
				for k := match + 1; k < len(stack); k++ {
					drop[stack[k].idx] = true
				}
				stack = stack[:match]
			} else {
				drop[i] = true
			}
		}
	}

	if len(stack) > 0 {
		firstUnclosed := stack[0].idx
		var prefix strings.Builder
		for i := 0; i < firstUnclosed; i++ {
			if !drop[i] {
				prefix.WriteRune(runes[i])
			}
		}
		if cleaned := trimEdgePunctuation(prefix.String()); cleaned != "" {
			return cleaned
		}
		for _, e := range stack {
			drop[e.idx] = true
		}
	}

	var b strings.Builder
	b.Grow(len(s))
	for i, r := range runes {
		if !drop[i] {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func normalizeSpaces(s string) string {
	return strings.TrimSpace(reMultiSpaces.ReplaceAllString(s, " "))
}

func trimEdgePunctuation(s string) string {
	return strings.Trim(strings.TrimSpace(s), "-—–·•:|｜/\\,，。、!！?？~～ ")
}
