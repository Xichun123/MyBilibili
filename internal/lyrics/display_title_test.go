package lyrics

import (
	"testing"

	"mybilibili/internal/bilibili"
)

func TestParseDisplayTitleRealWorldBilibili(t *testing.T) {
	cases := []struct {
		name          string
		raw, uploader string
		extraNoise    []string
		wantTitle     string
		wantArtist    string
		wantConfident bool
	}{
		{"bracket+book+promo", "【4K60FPS/Hi-Res无损】周杰伦《夜曲》官方MV高清修复版 (建议佩戴耳机)", "怀旧音乐搬运社", nil, "夜曲", "周杰伦", true},
		{"clickbait+book", "【Hi-Res无损】听了十年的青春回忆！周杰伦《晴天》官方MV 4K修复", "经典音乐馆", nil, "晴天", "周杰伦", true},
		{"book+artist+live", "全网最清晰！《十年》陈奕迅 2003红馆演唱会现场Live 4K修复", "港乐档案馆", nil, "十年 (Live)", "陈奕迅", true},
		{"pseudo_book_ost", "电影《不能说的秘密》主题曲 周杰伦 - 不能说的秘密 (官方MV)", "华语电影原声", nil, "周杰伦 - 不能说的秘密", "", true},
		{"pseudo_book_album", "【4K修复】周杰伦 - 夜曲 MV 2160P修复版 新专辑《最伟大的作品》即将发行", "某搬运UP", nil, "周杰伦 - 夜曲", "", true},
		{"jp_corner_collab", "『打上花火』DAOKO × 米津玄师 官方MV 1080P", "ACG音乐", nil, "打上花火", "DAOKO × 米津玄师", true},
		{"hyphen_cover_no_swap", "【高音质】林俊杰 - 晴天 (翻唱版)", "音乐人A", nil, "林俊杰 - 晴天 (翻唱)", "", true},
		{"clean_cjk_no_invert", "爱错 - 王力宏", "无损音乐合集", nil, "爱错 - 王力宏", "", false},
		{"clean_live_fallback", "晴天（Live 版）", "周杰伦官方频道", nil, "晴天（Live 版）", "", false},
		{"piano_version", "【无损】克罗地亚狂想曲 - 马克西姆 (钢琴独奏)", "古典音乐", nil, "克罗地亚狂想曲 (钢琴版)", "马克西姆", true},
		{"en_multi_word", "Queen - Bohemian Rhapsody (Official Video Remastered 4K)", "RockArchive", nil, "Bohemian Rhapsody", "Queen", true},
		{"en_hyphenated_song", "Taylor Swift - Anti-Hero (Official Music Video)", "PopHub", nil, "Anti-Hero", "Taylor Swift", true},
		{"alive_not_live_tag", "Sia - Alive (Official MV)", "PopMusic", nil, "Alive", "Sia", true},
		{"leading_number_song", "Lukas Graham - 7 Years (Official Music Video)", "PopMusic", nil, "7 Years", "Lukas Graham", true},
		{"multi_p_index_strip", "P03. 陈奕迅 - 富士山下 [无损FLAC]", "粤语金曲合集", nil, "陈奕迅 - 富士山下", "", true},
		{"zero_padded_index", "0006. 但愿人长久 - 王菲", "爱听歌的帅妈", nil, "但愿人长久 - 王菲", "", true},
		{"year_prefix_preserved", "2026.12.05 广州嘉年华现场", "音乐现场", nil, "2026.12.05 广州嘉年华现场", "", false},
		{"artist_bracket", "【初音ミク】千本桜【オリジナルMV】", "黑うさP搬运", nil, "千本桜", "初音ミク", true},
		{"whole_bracket_unwrap", "【周杰伦 - 稻香】", "搬运号", nil, "周杰伦 - 稻香", "", true},
		{"clickbait_right_drop", "晴天 - 听了十年还是那么好听，爷青回！", "搬运号", nil, "晴天", "", true},
		{"non_song_white_noise", "【自习室白噪音】下雨天咖啡馆学习专注2小时", "专注空间", nil, "【自习室白噪音】下雨天咖啡馆学习专注2小时", "", false},
		{"uploader_corroborates", "夜曲-周杰伦", "周杰伦", nil, "夜曲", "周杰伦", true},
		{"custom_extra_noise", "周杰伦 - 七里香 我的专属后缀", "周杰伦官方频道", []string{"我的专属后缀"}, "七里香", "周杰伦", true},
		{"quality_prefix_collab", "极限画质 周杰伦&蔡依林《给我一首歌的时间》官方现场版", "同学们的音乐君", nil, "给我一首歌的时间 (Live)", "周杰伦&蔡依林", true},
		{"dup_concert_prefix", "Beyond Beyond的精彩《Beyond的精彩演唱会 第一场上下半场》", "Khalil在花田", nil, "Beyond的精彩演唱会 第一场上下半场", "", true},
		{"concert_long_tail", "《斑马，斑马》- 宋冬野 总有一首歌让你感动 2018澳大利亚专场演唱会", "民谣现场", nil, "斑马，斑马 (Live)", "宋冬野", true},
		{"promo_mv_suffix_guard", "《茶花开了》MV温暖上线啦!", "王睿卓rAYe", nil, "茶花开了", "", true},
		{"quoted_lyric_tail", "【Hi-Res无损音质】 | 《情歌》 - 梁静茹 -'你写给我 我的第一首歌'", "VV音乐局", nil, "情歌", "梁静茹", true},
		{"hyphenated_artist", "【无损】A-Lin《给我一个理由忘记》官方MV", "华语音乐", nil, "给我一个理由忘记", "A-Lin", true},
		{"inline_noise_punct", "【BEYOND】最好听的16首歌曲，无损音质、同步歌词", "经典老歌", nil, "【BEYOND】最好听的16首歌曲，同步歌词", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseDisplayTitle(tc.raw, tc.uploader, tc.extraNoise)
			if got.Title != tc.wantTitle || got.Artist != tc.wantArtist || got.Confident != tc.wantConfident {
				t.Fatalf("ParseDisplayTitle(%q, %q) = %+v; want Title=%q Artist=%q Confident=%v",
					tc.raw, tc.uploader, got, tc.wantTitle, tc.wantArtist, tc.wantConfident)
			}
		})
	}
}

func TestParseTrackDisplayTitleMultiPGenericPartFallback(t *testing.T) {
	tr := bilibili.Track{
		BVID: "BV1TEST001", CID: 101,
		Title: "【4K修复】周杰伦《以父之名》官方MV", PartTitle: "P1", Artist: "搬运号",
		Page: 1, TotalPages: 2,
	}
	if got := ParseTrackDisplayTitle(tr, nil); got.Title != "以父之名" || got.Artist != "周杰伦" {
		t.Fatalf("expected fallback to outer title for generic part P1, got %+v", got)
	}

	tr2 := bilibili.Track{
		BVID: "BV1TEST002", CID: 202,
		Title: "【华语无损50首】经典合集", PartTitle: "012. 陶喆 - 爱很简单 [无损]", Artist: "合集搬运",
		Page: 12, TotalPages: 50,
	}
	if got2 := ParseTrackDisplayTitle(tr2, nil); got2.Title != "陶喆 - 爱很简单" {
		t.Fatalf("expected cleaned part title, got %+v", got2)
	}
}

func assertBalancedBrackets(t *testing.T, s string) {
	t.Helper()
	var stack []rune
	for _, r := range s {
		switch r {
		case '(', '（', '[', '【':
			stack = append(stack, r)
		case ')', '）', ']', '】':
			if len(stack) == 0 || !bracketsMatch(stack[len(stack)-1], r) {
				t.Fatalf("unbalanced closing bracket %q in %q", r, s)
			}
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) > 0 {
		t.Fatalf("unclosed left bracket(s) %q in %q", string(stack), s)
	}
}

func TestParseDisplayTitleNoUnclosedBrackets(t *testing.T) {
	cases := []struct {
		name       string
		raw        string
		uploader   string
		extraNoise []string
		wantTitle  string
		wantArtist string
	}{
		{
			name:       "paren_with_trailing_live_tag",
			raw:        "【4K无损】周杰伦 - 晴天 (叶惠美专辑官方高清现场版 Live)",
			uploader:   "经典现场",
			wantTitle:  "晴天 (叶惠美专辑官方高清现场版 Live)",
			wantArtist: "周杰伦",
		},
		{
			name:       "paren_with_inline_separator_noise",
			raw:        "周杰伦 - 晴天 (叶惠美专辑官方高清现场版 - 官方MV)",
			uploader:   "经典现场",
			wantTitle:  "晴天 (叶惠美专辑官方高清现场版)",
			wantArtist: "周杰伦",
		},
		{
			name:       "en_remastered_version_in_paren",
			raw:        "宇多田光 - First Love (2022 Remastered Ver.)",
			uploader:   "日音收藏",
			wantTitle:  "First Love (2022 Remastered Ver.)",
			wantArtist: "宇多田光",
		},
		{
			name:       "en_remastered_live_in_paren",
			raw:        "Utada Hikaru - First Love (2022 Remastered Live)",
			uploader:   "JPopArchive",
			wantTitle:  "First Love (2022 Remastered Live)",
			wantArtist: "Utada Hikaru",
		},
		{
			name:       "en_remastered_sep_official_audio",
			raw:        "Utada Hikaru - First Love (2022 Remastered - Official Audio)",
			uploader:   "JPopArchive",
			wantTitle:  "First Love (2022 Remastered)",
			wantArtist: "Utada Hikaru",
		},
		{
			name:       "taylors_version_preserved",
			raw:        "Taylor Swift - Love Story (Taylor's Version)",
			uploader:   "PopArchive",
			wantTitle:  "Love Story (Taylor's Version)",
			wantArtist: "Taylor Swift",
		},
		{
			name:       "fullwidth_paren_with_live",
			raw:        "周杰伦 - 晴天（叶惠美专辑官方高清现场版 Live）",
			uploader:   "经典现场",
			wantTitle:  "晴天（叶惠美专辑官方高清现场版 Live）",
			wantArtist: "周杰伦",
		},
		{
			name:       "square_bracket_with_remastered_ver",
			raw:        "Utada Hikaru - First Love [2022 Remastered Ver.]",
			uploader:   "JPopArchive",
			wantTitle:  "First Love [2022 Remastered Ver.]",
			wantArtist: "Utada Hikaru",
		},
		{
			name:       "corner_bracket_with_year",
			raw:        "周杰伦 - 晴天【叶惠美专辑 2003】",
			uploader:   "周杰伦",
			wantTitle:  "晴天【叶惠美专辑 2003】",
			wantArtist: "周杰伦",
		},
		{
			name:       "truncated_unclosed_cn_paren",
			raw:        "周杰伦 - 晴天 (叶惠美专辑官方高清现场版",
			uploader:   "周杰伦",
			wantTitle:  "晴天 (Live)",
			wantArtist: "周杰伦",
		},
		{
			name:       "truncated_unclosed_en_paren",
			raw:        "Utada Hikaru - First Love (2022 Remastered",
			uploader:   "JPopArchive",
			wantTitle:  "First Love",
			wantArtist: "Utada Hikaru",
		},
		{
			name:       "fallback_unclosed_paren",
			raw:        "晴天 (叶惠美专辑官方高清现场版",
			uploader:   "某UP主",
			wantTitle:  "晴天",
			wantArtist: "",
		},
		{
			name:       "fallback_unclosed_en_paren",
			raw:        "First Love (2022 Remastered",
			uploader:   "某UP主",
			wantTitle:  "First Love",
			wantArtist: "",
		},
		{
			name:       "extra_noise_strips_closing_paren",
			raw:        "Utada Hikaru - First Love (2022 Remastered)",
			uploader:   "JPopArchive",
			extraNoise: []string{"Remastered)"},
			wantTitle:  "First Love",
			wantArtist: "Utada Hikaru",
		},
		{
			name:       "unclosed_fullwidth_and_square_and_corner",
			raw:        "晴天（现场版",
			uploader:   "某UP主",
			wantTitle:  "晴天",
			wantArtist: "",
		},
		{
			name:       "unclosed_square_bracket",
			raw:        "First Love [2022 Remastered",
			uploader:   "某UP主",
			wantTitle:  "First Love",
			wantArtist: "",
		},
		{
			name:       "unclosed_corner_bracket",
			raw:        "晴天【叶惠美专辑",
			uploader:   "某UP主",
			wantTitle:  "晴天",
			wantArtist: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseDisplayTitle(tc.raw, tc.uploader, tc.extraNoise)
			assertBalancedBrackets(t, got.Title)
			assertBalancedBrackets(t, got.Artist)
			if got.Title != tc.wantTitle || got.Artist != tc.wantArtist {
				t.Fatalf("ParseDisplayTitle(%q) = Title:%q Artist:%q; want Title:%q Artist:%q",
					tc.raw, got.Title, got.Artist, tc.wantTitle, tc.wantArtist)
			}
		})
	}
}
