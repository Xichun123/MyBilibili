package lyrics

import (
	"testing"

	"mybilibili/internal/bilibili"
)

func TestParseDisplayTitleRealWorldBilibili(t *testing.T) {
	cases := []struct {
		name          string
		raw           string
		uploader      string
		extraNoise    []string
		wantTitle     string
		wantArtist    string
		wantConfident bool
	}{
		{
			name:          "bracket tags + book title + trailing promo",
			raw:           "【4K60FPS/Hi-Res无损】周杰伦《夜曲》官方MV高清修复版 (建议佩戴耳机)",
			uploader:      "怀旧音乐搬运社",
			wantTitle:     "夜曲",
			wantArtist:    "周杰伦",
			wantConfident: true,
		},
		{
			name:          "emotional clickbait before artist and book title",
			raw:           "【Hi-Res无损】听了十年的青春回忆！周杰伦《晴天》官方MV 4K修复",
			uploader:      "经典音乐馆",
			wantTitle:     "晴天",
			wantArtist:    "周杰伦",
			wantConfident: true,
		},
		{
			name:          "book title then artist + live tag preserved",
			raw:           "全网最清晰！《十年》陈奕迅 2003红馆演唱会现场Live 4K修复",
			uploader:      "港乐档案馆",
			wantTitle:     "十年 (Live)",
			wantArtist:    "陈奕迅",
			wantConfident: true,
		},
		{
			name:          "pseudo book title movie OST skipped for real song",
			raw:           "电影《不能说的秘密》主题曲 周杰伦 - 不能说的秘密 (官方MV)",
			uploader:      "华语电影原声",
			wantTitle:     "周杰伦 - 不能说的秘密",
			wantArtist:    "",
			wantConfident: true,
		},
		{
			name:          "pseudo book title album promo ignored",
			raw:           "【4K修复】周杰伦 - 夜曲 MV 2160P修复版 新专辑《最伟大的作品》即将发行",
			uploader:      "某搬运UP",
			wantTitle:     "周杰伦 - 夜曲",
			wantArtist:    "",
			wantConfident: true,
		},
		{
			name:          "Japanese corner brackets with artist before",
			raw:           "【中日双语】米津玄师「Lemon」官方MV (Hi-Res无损)",
			uploader:      "日音搬运",
			wantTitle:     "Lemon",
			wantArtist:    "米津玄师",
			wantConfident: true,
		},
		{
			name:          "Japanese double corner brackets with collab artist after",
			raw:           "『打上花火』DAOKO × 米津玄师 官方MV 1080P",
			uploader:      "ACG音乐",
			wantTitle:     "打上花火",
			wantArtist:    "DAOKO × 米津玄师",
			wantConfident: true,
		},
		{
			name:          "hyphen separator with cover version tag preserved without CJK swap risk",
			raw:           "【高音质】林俊杰 - 晴天 (翻唱版)",
			uploader:      "音乐人A",
			wantTitle:     "林俊杰 - 晴天 (翻唱)",
			wantArtist:    "",
			wantConfident: true,
		},
		{
			name:          "already clean CJK song-artist stays intact and never inverts",
			raw:           "爱错 - 王力宏",
			uploader:      "无损音乐合集",
			wantTitle:     "爱错 - 王力宏",
			wantArtist:    "",
			wantConfident: false,
		},
		{
			name:          "already clean Live title preserved untouched",
			raw:           "王力宏 - 爱错 Live",
			uploader:      "音乐现场",
			wantTitle:     "王力宏 - 爱错 Live",
			wantArtist:    "",
			wantConfident: false,
		},
		{
			name:          "already clean parenthesized Live version preserved in fallback",
			raw:           "晴天（Live 版）",
			uploader:      "周杰伦官方频道",
			wantTitle:     "晴天（Live 版）",
			wantArtist:    "",
			wantConfident: false,
		},
		{
			name:          "piano version preserved",
			raw:           "【无损】克罗地亚狂想曲 - 马克西姆 (钢琴独奏)",
			uploader:      "古典音乐",
			wantTitle:     "克罗地亚狂想曲 (钢琴版)",
			wantArtist:    "马克西姆",
			wantConfident: true,
		},
		{
			name:          "English multi-word song title NOT chopped",
			raw:           "Queen - Bohemian Rhapsody (Official Video Remastered 4K)",
			uploader:      "RockArchive",
			wantTitle:     "Bohemian Rhapsody",
			wantArtist:    "Queen",
			wantConfident: true,
		},
		{
			name:          "English hyphenated song title NOT split on bare hyphen",
			raw:           "Taylor Swift - Anti-Hero (Official Music Video)",
			uploader:      "PopHub",
			wantTitle:     "Anti-Hero",
			wantArtist:    "Taylor Swift",
			wantConfident: true,
		},
		{
			name:          "word containing live/cover does NOT false-trigger version tag",
			raw:           "Sia - Alive (Official MV)",
			uploader:      "PopMusic",
			wantTitle:     "Alive",
			wantArtist:    "Sia",
			wantConfident: true,
		},
		{
			name:          "leading number song title preserved",
			raw:           "Lukas Graham - 7 Years (Official Music Video)",
			uploader:      "PopMusic",
			wantTitle:     "7 Years",
			wantArtist:    "Lukas Graham",
			wantConfident: true,
		},
		{
			name:          "multi-P numbering stripped cleanly without CJK inversion",
			raw:           "P03. 陈奕迅 - 富士山下 [无损FLAC]",
			uploader:      "粤语金曲合集",
			wantTitle:     "陈奕迅 - 富士山下",
			wantArtist:    "",
			wantConfident: true,
		},
		{
			name:          "leading non-noise artist bracket extracted",
			raw:           "【初音ミク】千本桜【オリジナルMV】",
			uploader:      "黑うさP搬运",
			wantTitle:     "千本桜",
			wantArtist:    "初音ミク",
			wantConfident: true,
		},
		{
			name:          "whole bracket unwrapped",
			raw:           "【周杰伦 - 稻香】",
			uploader:      "搬运号",
			wantTitle:     "周杰伦 - 稻香",
			wantArtist:    "",
			wantConfident: true,
		},
		{
			name:          "clickbait right side dropped instead of becoming song",
			raw:           "晴天 - 听了十年还是那么好听，爷青回！",
			uploader:      "搬运号",
			wantTitle:     "晴天",
			wantArtist:    "",
			wantConfident: true,
		},
		{
			name:          "non-song white noise preserves topic bracket on fallback",
			raw:           "【自习室白噪音】下雨天咖啡馆学习专注2小时",
			uploader:      "专注空间",
			wantTitle:     "【自习室白噪音】下雨天咖啡馆学习专注2小时",
			wantArtist:    "",
			wantConfident: false,
		},
		{
			name:          "low-confidence clickbait only strips noise bracket",
			raw:           "【Hi-Res无损】当我失恋第100天在凌晨三点听着这首神曲哭了出来",
			uploader:      "深夜电台",
			wantTitle:     "当我失恋第100天在凌晨三点听着这首神曲哭了出来",
			wantArtist:    "",
			wantConfident: false,
		},
		{
			name:          "uploader corroborates song-artist order",
			raw:           "夜曲-周杰伦",
			uploader:      "周杰伦",
			wantTitle:     "夜曲",
			wantArtist:    "周杰伦",
			wantConfident: true,
		},
		{
			name:          "already clean title stays untouched",
			raw:           "流星雨",
			uploader:      "F4",
			wantTitle:     "流星雨",
			wantArtist:    "",
			wantConfident: false,
		},
		{
			name:          "custom noise words removed",
			raw:           "周杰伦 - 七里香 我的专属后缀",
			uploader:      "周杰伦官方频道",
			extraNoise:    []string{"我的专属后缀"},
			wantTitle:     "七里香",
			wantArtist:    "周杰伦",
			wantConfident: true,
		},
		{
			name:          "real bilibili quality prefix stripped before collab artist",
			raw:           "极限画质 周杰伦&蔡依林《给我一首歌的时间》官方现场版",
			uploader:      "同学们的音乐君",
			wantTitle:     "给我一首歌的时间 (Live)",
			wantArtist:    "周杰伦&蔡依林",
			wantConfident: true,
		},
		{
			name:          "real bilibili duplicated concert prefix never becomes artist",
			raw:           "Beyond Beyond的精彩《Beyond的精彩演唱会 第一场上下半场》",
			uploader:      "Khalil在花田",
			wantTitle:     "Beyond的精彩演唱会 第一场上下半场",
			wantArtist:    "",
			wantConfident: true,
		},
		{
			name:          "real bilibili book title before artist and long concert tail",
			raw:           "《斑马，斑马》- 宋冬野 总有一首歌让你感动 2018澳大利亚专场演唱会",
			uploader:      "民谣现场",
			wantTitle:     "斑马，斑马 (Live)",
			wantArtist:    "宋冬野",
			wantConfident: true,
		},
		{
			name:          "real bilibili 4K60帧 and (10P) stripped from concert title",
			raw:           "周杰伦2026嘉年华演唱会广州站 4K60帧现场全程（10P）",
			uploader:      "演唱会搬运",
			wantTitle:     "周杰伦2026嘉年华演唱会广州站 现场全程",
			wantArtist:    "",
			wantConfident: false,
		},
		{
			name:          "real bilibili bracket artist prioritized over promo MV suffix",
			raw:           "【王睿卓x林晨阳】《茶花开了》MV温暖上线啦!",
			uploader:      "王睿卓rAYe",
			wantTitle:     "茶花开了",
			wantArtist:    "王睿卓x林晨阳",
			wantConfident: true,
		},
		{
			name:          "real bilibili promo MV suffix without bracket artist rejected",
			raw:           "《茶花开了》MV温暖上线啦!",
			uploader:      "王睿卓rAYe",
			wantTitle:     "茶花开了",
			wantArtist:    "",
			wantConfident: true,
		},
		{
			name:          "real bilibili quoted lyric tail after artist stripped",
			raw:           "【Hi-Res无损音质】 | 《情歌》 - 梁静茹 -'你写给我 我的第一首歌'",
			uploader:      "VV音乐局",
			wantTitle:     "情歌",
			wantArtist:    "梁静茹",
			wantConfident: true,
		},
		{
			name:          "hyphenated artist name preserved",
			raw:           "【无损】A-Lin《给我一个理由忘记》官方MV",
			uploader:      "华语音乐",
			wantTitle:     "给我一个理由忘记",
			wantArtist:    "A-Lin",
			wantConfident: true,
		},
		{
			name:          "real bilibili inline noise strip collapses orphan punctuation",
			raw:           "【BEYOND】最好听的16首歌曲，无损音质、同步歌词",
			uploader:      "经典老歌",
			wantTitle:     "【BEYOND】最好听的16首歌曲，同步歌词",
			wantArtist:    "",
			wantConfident: false,
		},
		{
			name:          "real bilibili 4-digit zero-padded leading index stripped",
			raw:           "0006. 但愿人长久 - 王菲",
			uploader:      "爱听歌的帅妈",
			wantTitle:     "但愿人长久 - 王菲",
			wantArtist:    "",
			wantConfident: true,
		},
		{
			name:          "real bilibili 4-digit zero-padded bracket index stripped",
			raw:           "[0004] 传奇 - 王菲",
			uploader:      "爱听歌的帅妈",
			wantTitle:     "传奇 - 王菲",
			wantArtist:    "",
			wantConfident: true,
		},
		{
			name:          "4-digit year date prefix never stripped",
			raw:           "2026.12.05 广州嘉年华现场",
			uploader:      "音乐现场",
			wantTitle:     "2026.12.05 广州嘉年华现场",
			wantArtist:    "",
			wantConfident: false,
		},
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
		BVID:       "BV1TEST001",
		CID:        101,
		Title:      "【4K修复】周杰伦《以父之名》官方MV",
		PartTitle:  "P1",
		Artist:     "搬运号",
		Page:       1,
		TotalPages: 2,
	}
	got := ParseTrackDisplayTitle(tr, nil)
	if got.Title != "以父之名" || got.Artist != "周杰伦" {
		t.Fatalf("expected fallback to outer title for generic part P1, got %+v", got)
	}

	tr2 := bilibili.Track{
		BVID:       "BV1TEST002",
		CID:        202,
		Title:      "【华语无损50首】经典合集",
		PartTitle:  "012. 陶喆 - 爱很简单 [无损]",
		Artist:     "合集搬运",
		Page:       12,
		TotalPages: 50,
	}
	got2 := ParseTrackDisplayTitle(tr2, nil)
	if got2.Title != "陶喆 - 爱很简单" {
		t.Fatalf("expected cleaned part title, got %+v", got2)
	}
}
