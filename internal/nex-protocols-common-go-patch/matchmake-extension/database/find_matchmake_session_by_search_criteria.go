package database

import (
	"fmt"
	"os"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/PretendoNetwork/nex-go/v2"
	"github.com/PretendoNetwork/nex-go/v2/types"
	common_globals "github.com/PretendoNetwork/nex-protocols-common-go/v2/globals"
	"github.com/PretendoNetwork/nex-protocols-go/v2/match-making/constants"
	match_making_types "github.com/PretendoNetwork/nex-protocols-go/v2/match-making/types"
	pqextended "github.com/PretendoNetwork/pq-extended"
)

const wiiSportsClubGameModeRegionMask uint32 = 0xC00

// Region bits (0xC00) in the game mode: 0x800 = EUR, 0x400 = USA. A console
// only searches for its own region's value, as on the original service.
// Console evidence (2026-10-11): same-region pairs reach the match; cross-region
// pairs get the PIA mesh up and then stall. Cross-region pairing is therefore
// OFF unless PN_WIISPORTSCLUB_CROSS_REGION=1, in which case the region bits are
// masked out on both sides of the comparison (sessions are stored without them).
func crossRegionMatchmaking() bool { return os.Getenv("PN_WIISPORTSCLUB_CROSS_REGION") == "1" }

func gameModeMask() uint32 {
	if crossRegionMatchmaking() {
		return wiiSportsClubGameModeRegionMask
	}
	return 0
}

// FindMatchmakeSessionBySearchCriteria finds matchmake sessions with the given search criterias
func FindMatchmakeSessionBySearchCriteria(manager *common_globals.MatchmakingManager, connection *nex.PRUDPConnection, searchCriterias []match_making_types.MatchmakeSessionSearchCriteria, resultRange types.ResultRange, sourceMatchmakeSession *match_making_types.MatchmakeSession) ([]match_making_types.MatchmakeSession, *nex.Error) {
	resultMatchmakeSessions := make([]match_making_types.MatchmakeSession, 0)

	endpoint := connection.Endpoint().(*nex.PRUDPEndPoint)

	var friendList []uint32
	if manager.GetUserFriendPIDs != nil {
		friendList = manager.GetUserFriendPIDs(uint32(connection.PID()))
	}
	_ = friendList

	if resultRange.Offset == math.MaxUint32 {
		resultRange.Offset = 0
	}

	for _, searchCriteria := range searchCriterias {
		searchStatement := `SELECT
			g.id,
			g.owner_pid,
			g.host_pid,
			g.min_participants,
			g.max_participants,
			g.participation_policy,
			g.policy_argument,
			g.flags,
			g.state,
			g.description,
			array_length(g.participants, 1),
			g.started_time,
			ms.game_mode,
			ms.attribs,
			ms.open_participation,
			ms.matchmake_system_type,
			ms.application_buffer,
			ms.progress_score,
			ms.session_key,
			ms.option_zero,
			ms.matchmake_param,
			ms.user_password,
			ms.refer_gid,
			ms.user_password_enabled,
			ms.system_password_enabled,
			ms.codeword
			FROM matchmaking.gatherings AS g
			INNER JOIN matchmaking.matchmake_sessions AS ms ON ms.id = g.id
			WHERE
			g.registered=true AND
			g.type='MatchmakeSession' AND
			ms.refer_gid=$1 AND
			ms.codeword=$2 AND
			array_length(ms.attribs, 1)=$3 AND
			(CASE WHEN g.participation_policy=98 THEN true ELSE true END) AND
			(CASE WHEN $4=true THEN ms.open_participation=true ELSE true END) AND
			(CASE WHEN $5=true THEN g.host_pid <> 0 ELSE true END) AND
			(CASE WHEN $6=true THEN ms.user_password_enabled=false ELSE true END) AND
			(CASE WHEN $7=true THEN ms.system_password_enabled=false ELSE true END)`

		var valid bool = true
		for i, attrib := range searchCriteria.Attribs {
			// * Ignore attribute 1 here, reserved for the selection method
			if i == 1 {
				continue;
			}

			if attrib != "" {
				before, after, found := strings.Cut(string(attrib), ",")
				if found {
					min, err := strconv.ParseUint(before, 10, 32)
					if err != nil {
						valid = false
						break
					}

					max, err := strconv.ParseUint(after, 10, 32)
					if err != nil {
						valid = false
						break
					}

					searchStatement += fmt.Sprintf(` AND ms.attribs[%d] BETWEEN %d AND %d`, i + 1, min, max)
				} else {
					value, err := strconv.ParseUint(before, 10, 32)
					if err != nil {
						valid = false
						break
					}

					searchStatement += fmt.Sprintf(` AND ms.attribs[%d]=%d`, i + 1, value)
				}
			}
		}

		// * Search criteria is invalid, continue to next one
		if !valid {
			continue
		}

		if searchCriteria.MaxParticipants != "" {
			before, after, found := strings.Cut(string(searchCriteria.MaxParticipants), ",")
			if found {
				min, err := strconv.ParseUint(before, 10, 16)
				if err != nil {
					continue
				}

				max, err := strconv.ParseUint(after, 10, 16)
				if err != nil {
					continue
				}

				searchStatement += fmt.Sprintf(` AND g.max_participants BETWEEN %d AND %d`, min, max)
			} else {
				value, err := strconv.ParseUint(before, 10, 16)
				if err != nil {
					continue
				}

				searchStatement += fmt.Sprintf(` AND g.max_participants=%d`, value)
			}
		}

		if searchCriteria.MinParticipants != "" {
			before, after, found := strings.Cut(string(searchCriteria.MinParticipants), ",")
			if found {
				min, err := strconv.ParseUint(before, 10, 16)
				if err != nil {
					continue
				}

				max, err := strconv.ParseUint(after, 10, 16)
				if err != nil {
					continue
				}

				searchStatement += fmt.Sprintf(` AND g.min_participants BETWEEN %d AND %d`, min, max)
			} else {
				value, err := strconv.ParseUint(before, 10, 16)
				if err != nil {
					continue
				}

				searchStatement += fmt.Sprintf(` AND g.min_participants=%d`, value)
			}
		}

		if searchCriteria.GameMode != "" {
			before, after, found := strings.Cut(string(searchCriteria.GameMode), ",")
			if found {
				min, err := strconv.ParseUint(before, 10, 32)
				if err != nil {
					continue
				}

				max, err := strconv.ParseUint(after, 10, 32)
				if err != nil {
					continue
				}

				searchStatement += fmt.Sprintf(` AND (ms.game_mode & ~%d) BETWEEN %d AND %d`, gameModeMask(), uint32(min)&^gameModeMask(), uint32(max)&^gameModeMask())
			} else {
				value, err := strconv.ParseUint(before, 10, 32)
				if err != nil {
					continue
				}

				searchStatement += fmt.Sprintf(` AND (ms.game_mode & ~%d)=%d`, gameModeMask(), uint32(value)&^gameModeMask())
			}
		}

		if searchCriteria.MatchmakeSystemType != "" {
			before, after, found := strings.Cut(string(searchCriteria.MatchmakeSystemType), ",")
			if found {
				min, err := strconv.ParseUint(before, 10, 32)
				if err != nil {
					continue
				}

				max, err := strconv.ParseUint(after, 10, 32)
				if err != nil {
					continue
				}

				searchStatement += fmt.Sprintf(` AND ms.matchmake_system_type BETWEEN %d AND %d`, min, max)
			} else {
				value, err := strconv.ParseUint(before, 10, 32)
				if err != nil {
					continue
				}

				searchStatement += fmt.Sprintf(` AND ms.matchmake_system_type=%d`, value)
			}
		}

		// * Filter full sessions if necessary
		if searchCriteria.VacantOnly {
			// * Account for the VacantParticipants when searching for sessions (if given)
			if searchCriteria.VacantParticipants == 0 {
				searchStatement += ` AND array_length(g.participants, 1) + 1 <= g.max_participants`
			} else {
				searchStatement += fmt.Sprintf(` AND array_length(g.participants, 1) + %d <= g.max_participants`, searchCriteria.VacantParticipants)
			}
		}

		switch constants.SelectionMethod(searchCriteria.SelectionMethod) {
		case constants.SelectionMethodRandom:
			// * Random global
			searchStatement += ` ORDER BY RANDOM()`
		case constants.SelectionMethodNearestNeighbor:
			// * Closest attribute
			attribute1, err := strconv.ParseUint(string(searchCriteria.Attribs[1]), 10, 32)
			if err != nil {
				common_globals.Logger.Warning("NearestNeighbor: Attribs[1] parsing failed, defaulting to 0")
				attribute1 = 0
			}

			searchStatement += fmt.Sprintf(` ORDER BY abs(%d - ms.attribs[2])`, attribute1)
		case constants.SelectionMethodBroadenRange:
			// * Ranked

			// TODO - Actually implement ranked matchmaking, using closest attribute at the moment
			attribute1, err := strconv.ParseUint(string(searchCriteria.Attribs[1]), 10, 32)
			if err != nil {
				common_globals.Logger.Warning("BroadenRange: Attribs[1] parsing failed, defaulting to 0")
				attribute1 = 0
			}

			searchStatement += fmt.Sprintf(` ORDER BY abs(%d - ms.attribs[2])`, attribute1)
		case constants.SelectionMethodProgressScore:
			// * Progress Score

			// * We can only use this when doing auto-matchmake
			if sourceMatchmakeSession == nil {
				continue
			}

			searchStatement += fmt.Sprintf(` ORDER BY abs(%d - ms.progress_score)`, sourceMatchmakeSession.ProgressScore)
		case constants.SelectionMethodBroadenRangeWithProgressScore:
			// * Ranked + Progress

			// TODO - Actually implement ranked matchmaking, using closest attribute at the moment

			// * We can only use this when doing auto-matchmake
			if sourceMatchmakeSession == nil {
				continue
			}

			if searchCriteria.Attribs[1] != "" {
				attribute1, err := strconv.ParseUint(string(searchCriteria.Attribs[1]), 10, 32)
				if err != nil {
					common_globals.Logger.Warning("Block 3: Attribs[1] parsing failed, defaulting to 0")
					attribute1 = 0
				}

				// TODO - Should the attribute and the progress score actually weigh the same?
				searchStatement += fmt.Sprintf(` ORDER BY abs(%d - ms.attribs[2] + %d - ms.progress_score)`, attribute1, sourceMatchmakeSession.ProgressScore)
			}

		// case constants.SelectionMethodScoreBased: // * According to notes this is related with the MatchmakeParam. TODO - Implement this
		}

		// * If the ResultRange inside the MatchmakeSessionSearchCriteria is valid (only present on NEX 4.0+), use that
		// * Otherwise, use the one given as argument
		if searchCriteria.ResultRange.Length != 0 {
			searchStatement += fmt.Sprintf(` LIMIT %d OFFSET %d`, uint32(searchCriteria.ResultRange.Length), uint32(searchCriteria.ResultRange.Offset))
		} else {
			// * Since we use one ResultRange for all searches, limit the total length to the one specified
			// * but apply the same offset to all queries
			searchStatement += fmt.Sprintf(` LIMIT %d OFFSET %d`, uint32(resultRange.Length) - uint32(len(resultMatchmakeSessions)), uint32(resultRange.Offset))
		}

		if i := strings.Index(searchStatement, "system_password_enabled=false ELSE true END)"); i >= 0 {
			fmt.Printf("[MM-SEARCH] pid=%d refer=%d codeword=%q nattribs=%d attribs=%q min=%q max=%q gameMode=%q sysType=%q vacantOnly=%v vacantN=%d excl(lock=%v nonhost=%v userpw=%v syspw=%v) method=%d extra=%s\n",
				connection.PID(), searchCriteria.ReferGID, searchCriteria.CodeWord, len(searchCriteria.Attribs), searchCriteria.Attribs,
				searchCriteria.MinParticipants, searchCriteria.MaxParticipants, searchCriteria.GameMode, searchCriteria.MatchmakeSystemType,
				searchCriteria.VacantOnly, searchCriteria.VacantParticipants, searchCriteria.ExcludeLocked, searchCriteria.ExcludeNonHostPID,
				searchCriteria.ExcludeUserPasswordSet, searchCriteria.ExcludeSystemPasswordSet, searchCriteria.SelectionMethod,
				searchStatement[i+len("system_password_enabled=false ELSE true END)"):])
		}
		defer func() {
			if drows, derr := manager.Database.Query(`SELECT g.id, g.registered, g.state, g.host_pid, COALESCE(array_length(g.participants,1),0), g.min_participants, g.max_participants, ms.game_mode, ms.attribs, ms.refer_gid, ms.codeword, ms.open_participation, ms.matchmake_system_type FROM matchmaking.gatherings g JOIN matchmaking.matchmake_sessions ms ON ms.id=g.id ORDER BY g.id DESC LIMIT 4`); derr == nil {
				for drows.Next() {
					var id, host, np, mn, mx, gm, refer, st uint32
					var reg, open bool
					var state, sys uint32
					var attribs []uint32
					var cw string
					_ = st
					if e := drows.Scan(&id, &reg, &state, &host, &np, &mn, &mx, &gm, pqextended.Array(&attribs), &refer, &cw, &open, &sys); e == nil {
						fmt.Printf("[MM-SESSION] id=%d registered=%v state=%d host=%d players=%d min=%d max=%d gameMode=%d attribs=%v refer=%d codeword=%q open=%v sys=%d\n", id, reg, state, host, np, mn, mx, gm, attribs, refer, cw, open, sys)
					}
				}
				drows.Close()
			}
		}()
		rows, err := manager.Database.Query(searchStatement,
			searchCriteria.ReferGID,
			searchCriteria.CodeWord,
			len(searchCriteria.Attribs),
			searchCriteria.ExcludeLocked,
			searchCriteria.ExcludeNonHostPID,
			searchCriteria.ExcludeUserPasswordSet,
			searchCriteria.ExcludeSystemPasswordSet,
		)
		if err != nil {
			common_globals.Logger.Critical(err.Error())
			continue
		}

		for rows.Next() {
			resultMatchmakeSession := match_making_types.NewMatchmakeSession()
			var startedTime time.Time
			var resultAttribs []uint32
			var resultMatchmakeParam []byte

			err = rows.Scan(
				&resultMatchmakeSession.Gathering.ID,
				&resultMatchmakeSession.Gathering.OwnerPID,
				&resultMatchmakeSession.Gathering.HostPID,
				&resultMatchmakeSession.Gathering.MinimumParticipants,
				&resultMatchmakeSession.Gathering.MaximumParticipants,
				&resultMatchmakeSession.Gathering.ParticipationPolicy,
				&resultMatchmakeSession.Gathering.PolicyArgument,
				&resultMatchmakeSession.Gathering.Flags,
				&resultMatchmakeSession.Gathering.State,
				&resultMatchmakeSession.Gathering.Description,
				&resultMatchmakeSession.ParticipationCount,
				&startedTime,
				&resultMatchmakeSession.GameMode,
				pqextended.Array(&resultAttribs),
				&resultMatchmakeSession.OpenParticipation,
				&resultMatchmakeSession.MatchmakeSystemType,
				&resultMatchmakeSession.ApplicationBuffer,
				&resultMatchmakeSession.ProgressScore,
				&resultMatchmakeSession.SessionKey,
				&resultMatchmakeSession.Option,
				&resultMatchmakeParam,
				&resultMatchmakeSession.UserPassword,
				&resultMatchmakeSession.ReferGID,
				&resultMatchmakeSession.UserPasswordEnabled,
				&resultMatchmakeSession.SystemPasswordEnabled,
				&resultMatchmakeSession.CodeWord,
			)
			if err != nil {
				common_globals.Logger.Critical(err.Error())
				continue
			}

			resultMatchmakeSession.StartedTime = resultMatchmakeSession.StartedTime.FromTimestamp(startedTime)

			attributesSlice := make([]types.UInt32, len(resultAttribs))
			for i, value := range resultAttribs {
				attributesSlice[i] = types.NewUInt32(value)
			}
			resultMatchmakeSession.Attributes = attributesSlice

			matchmakeParamBytes := nex.NewByteStreamIn(resultMatchmakeParam, endpoint.LibraryVersions(), endpoint.ByteStreamSettings())
			resultMatchmakeSession.MatchmakeParam.ExtractFrom(matchmakeParamBytes)

			resultMatchmakeSessions = append(resultMatchmakeSessions, resultMatchmakeSession)
		}

		rows.Close()
	}

	return resultMatchmakeSessions, nil
}
