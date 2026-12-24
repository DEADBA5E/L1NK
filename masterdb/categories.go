package masterdb

var DefaultCategories = []Category{
	{Class: -0x80, Disable: 1, ID: 1, Name: "GENRE"},
	{Class: -0x7b, Disable: 1, ID: 6, Name: "BPM"},
	{Class: -0x7a, Disable: 1, ID: 7, Name: "RATING"},
	{Class: -0x79, Disable: 1, ID: 8, Name: "YEAR"},
	{Class: -0x78, Disable: 1, ID: 9, Name: "REMIXER"},
	{Class: -0x77, Disable: 1, ID: 10, Name: "LABEL"},
	{Class: -0x76, Disable: 1, ID: 11, Name: "ORIGINAL ARTIST"},
	{Class: -0x72, Disable: 1, ID: 15, Name: "COLOR"},
	{Class: -0x6e, Disable: 1, ID: 19, Name: "TIME"},
	{Class: -0x6d, Disable: 1, ID: 20, Name: "BITRATE"},
	{Class: -0x6c, Disable: 1, ID: 21, Name: "FILE NAME"},
	{Class: -0x68, Disable: 1, ID: 23, Name: "HOT CUE BANK"},
	{Class: -0x7f, ID: 2, Name: "ARTIST", Seq: 1},
	{Class: -0x7e, ID: 3, Name: "ALBUM", Seq: 2},
	{Class: -0x7d, ID: 4, Name: "TRACK", Seq: 3},
	{Class: -0x75, ID: 12, Name: "KEY", Seq: 4},
	{Class: -0x7c, ID: 5, Name: "PLAYLIST", Seq: 5},
	{Class: -0x6b, ID: 22, Name: "HISTORY", Seq: 6},
	{Class: -0x6f, ID: 18, Name: "SEARCH", Seq: 7},
	{Class: -0x56, Disable: 2, ID: 26, Name: "MATCHING", Seq: 8},
	{Class: -0x70, ID: 17, Name: "FOLDER", Seq: 9},
	{Class: -0x74, Disable: 5, ID: 27, Name: "DATE ADDED", Seq: 10},
}

var DefaultColors = []Color{
	{Comment: "Pink", ID: 1, SortKey: 1}, {Comment: "Red", ID: 2, SortKey: 2}, {Comment: "Orange", ID: 3, SortKey: 3}, {Comment: "Yellow", ID: 4, SortKey: 4},
	{Comment: "Green", ID: 5, SortKey: 5}, {Comment: "Aqua", ID: 6, SortKey: 6}, {Comment: "Blue", ID: 7, SortKey: 7}, {Comment: "Purple", ID: 8, SortKey: 8},
}
