package globals

// NEX configuration for "Wii Sports Club" (Wii U, Nintendo, 2013).
//
// Access key and NGS build come from kinnay.github.io's public Wii U NEX
// database (entry "Wii Sports Club", id 269676800 = 0x1012f100, key
// "4d324052", branch origin/project/appsp, build 3_4_24_4_0). The retail RPX
// (S_PLUS1.rpx) hard-codes THREE title IDs, one per release:
//
//	0005000010144D00
//	000500001012F100   <- the one in kinnay's database
//	0005000010144E00
//
// A Wii U game server ID is the low 32 bits of the title ID, so the console
// asks NASC for one of GameServerIDs depending on which regional copy it is.
// This process does not look at the ID itself (the token is issued by the
// account/NASC layer, see README), but the NASC side must map ALL of them to
// this server or the game only works for one region.
const (
	GameServerID = "1012f100"
	AccessKey    = "4d324052"

	ServerBuildString = "branch:origin/project/appsp build:3_4_24_4_0"

	// PRUDP library version reported by both endpoints (kinnay build tag).
	NEXMajor = 3
	NEXMinor = 4
	NEXPatch = 24
)

// GameServerIDs: every regional game server ID found in the RPX.
var GameServerIDs = []string{"10144d00", "1012f100", "10144e00"}
