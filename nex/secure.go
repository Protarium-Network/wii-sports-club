package nex

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	nex "github.com/PretendoNetwork/nex-go/v2"
	"github.com/PretendoNetwork/nex-go/v2/types"
	common_datastore "github.com/PretendoNetwork/nex-protocols-common-go/v2/datastore"
	common_globals "github.com/PretendoNetwork/nex-protocols-common-go/v2/globals"
	common_matchmaking "github.com/PretendoNetwork/nex-protocols-common-go/v2/match-making"
	common_matchmaking_ext "github.com/PretendoNetwork/nex-protocols-common-go/v2/match-making-ext"
	common_matchmake_extension "github.com/PretendoNetwork/nex-protocols-common-go/v2/matchmake-extension"
	common_nat_traversal "github.com/PretendoNetwork/nex-protocols-common-go/v2/nat-traversal"
	common_ranking "github.com/PretendoNetwork/nex-protocols-common-go/v2/ranking"
	common_secure "github.com/PretendoNetwork/nex-protocols-common-go/v2/secure-connection"
	common_utility "github.com/PretendoNetwork/nex-protocols-common-go/v2/utility"
	datastore "github.com/PretendoNetwork/nex-protocols-go/v2/datastore"
	datastore_types "github.com/PretendoNetwork/nex-protocols-go/v2/datastore/types"
	matchmaking "github.com/PretendoNetwork/nex-protocols-go/v2/match-making"
	matchmaking_ext "github.com/PretendoNetwork/nex-protocols-go/v2/match-making-ext"
	matchmaking_types "github.com/PretendoNetwork/nex-protocols-go/v2/match-making/types"
	matchmake_extension "github.com/PretendoNetwork/nex-protocols-go/v2/matchmake-extension"
	nat_traversal "github.com/PretendoNetwork/nex-protocols-go/v2/nat-traversal"
	ranking "github.com/PretendoNetwork/nex-protocols-go/v2/ranking"
	secure "github.com/PretendoNetwork/nex-protocols-go/v2/secure-connection"
	utility "github.com/PretendoNetwork/nex-protocols-go/v2/utility"
	"github.com/Protarium-Network/wii-sports-club-nex/database"
	"github.com/Protarium-Network/wii-sports-club-nex/globals"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

var nexUniqueIDCounter atomic.Uint64

func init() { nexUniqueIDCounter.Store(uint64(time.Now().Unix()) << 16) }

var SecureServer *nex.PRUDPServer
var SecureEndpoint *nex.PRUDPEndPoint

func StartSecureServer() {
	SecureServer = nex.NewPRUDPServer()

	// See authentication.go: modern CONNECT-ACK signature (capture-verified).
	SecureServer.PRUDPV1Settings.LegacyConnectionSignature = false

	SecureEndpoint = nex.NewPRUDPEndPoint(1)
	SecureEndpoint.IsSecureEndPoint = true
	SecureEndpoint.ServerAccount = globals.SecureServerAccount
	SecureEndpoint.AccountDetailsByPID = globals.AccountDetailsByPID
	SecureEndpoint.AccountDetailsByUsername = globals.AccountDetailsByUsername
	SecureServer.BindPRUDPEndPoint(SecureEndpoint)

	SecureServer.LibraryVersions.SetDefault(nex.NewLibraryVersion(globals.NEXMajor, globals.NEXMinor, globals.NEXPatch))
	// Ranking >= 3.6.0 serializes RankingRankData.UpdateTime; without it every
	// entry after the first in a multi-row response is read at the wrong
	// offset (hit on the 3.4.x Mario & Sonic titles).
	SecureServer.LibraryVersions.Ranking = nex.NewLibraryVersion(3, 6, 0)
	// The 3.4.13 titles (Trine 2, Sochi) send MatchmakeSession in the pre-3.4
	// layout (no ProgressScore byte). Wii Sports Club's build is 3.4.24 on a
	// different NGS branch (appsp), so the default modern layout is used; set
	// PN_WIISPORTSCLUB_MM_LEGACY=1 to pin MatchMaking to 3.3.0 if a console
	// capture shows the old layout.
	if os.Getenv("PN_WIISPORTSCLUB_MM_LEGACY") == "1" {
		SecureServer.LibraryVersions.MatchMaking = nex.NewLibraryVersion(3, 3, 0)
	}
	SecureServer.AccessKey = globals.AccessKey

	SecureEndpoint.OnData(func(packet nex.PacketInterface) {
		request := packet.RMCMessage()
		if request == nil {
			return
		}
		pid := uint64(packet.Sender().PID())
		transport := packet.(nex.PRUDPPacketInterface)
		if !request.IsRequest {
			fmt.Printf("[WiiSportsClub Secure] source=%s PID=%d protocol=0x%02X reply call=%d success=%t result=0x%08X substream=%d seq=%d\n",
				packet.Sender().Address(), pid, request.ProtocolID, request.CallID, request.IsSuccess, request.ErrorCode, transport.SubstreamID(), transport.SequenceID())
			return
		}
		fmt.Printf("[WiiSportsClub Secure] source=%s PID=%d protocol=0x%02X method=0x%02X call=%d substream=%d seq=%d\n",
			packet.Sender().Address(), pid, request.ProtocolID, request.MethodID, request.CallID, transport.SubstreamID(), transport.SequenceID())
	})

	SecureEndpoint.OnConnectionEnded(func(connection *nex.PRUDPConnection) {
		fmt.Printf("[WiiSportsClub Secure] source=%s PID=%d disconnected\n", connection.Address(), uint64(connection.PID()))
	})

	// Wii Sports Club's online play (friend and random matches) goes through
	// MatchmakeExtension; the manager backs it and the plain matchmaking
	// protocols.
	globals.MatchmakingManager = common_globals.NewMatchmakingManager(SecureEndpoint, database.Postgres)
	globals.MatchmakingManager.GetUserFriendPIDs = globals.GetUserFriendPIDs

	registerSecureServerProtocols()
	registerServiceItem(SecureEndpoint)

	port, _ := strconv.Atoi(os.Getenv("PN_WIISPORTSCLUB_SECURE_PORT"))
	globals.Logger.Successf("[WiiSportsClub] Secure server listening on UDP %d", port)
	SecureServer.Listen(port)
}

// registerSecureServerProtocols wires up the secure-connection handshake,
// utility, ranking, DataStore and the matchmaking stack (NAT Traversal +
// MatchMaking + MatchMakingExt + MatchmakeExtension) - the protocol set the
// RPX's NEX build links.
func registerSecureServerProtocols() {
	secureProtocol := secure.NewProtocol()
	SecureEndpoint.RegisterServiceProtocol(secureProtocol)
	secureCommon := common_secure.NewCommonProtocol(secureProtocol)
	secureCommon.EnableInsecureRegister()
	secureCommon.OnAfterRegister = func(packet nex.PacketInterface, urls types.List[types.StationURL]) {
		conn := packet.Sender().(*nex.PRUDPConnection)
		fmt.Printf("[URLS] Register pid=%d cid=%d client-reported=%v stored=%v\n", uint64(conn.PID()), conn.ID, urls, conn.StationURLs)
	}
	secureCommon.CreateReportDBRecord = database.CreateReportDBRecord

	utilityProtocol := utility.NewProtocol()
	SecureEndpoint.RegisterServiceProtocol(utilityProtocol)
	// AcquireNexUniqueID is called at login (Cemu capture 2026-10-05); without
	// a generator the common handler fails and the console shows 106-0103.
	// Seeded from the clock so IDs stay unique across restarts.
	utilityCommon := common_utility.NewCommonProtocol(utilityProtocol)
	utilityCommon.GenerateNEXUniqueID = func() uint64 {
		return nexUniqueIDCounter.Add(1)
	}

	rankingProtocol := ranking.NewProtocol()
	SecureEndpoint.RegisterServiceProtocol(rankingProtocol)
	rankingCommon := common_ranking.NewCommonProtocol(rankingProtocol)
	rankingCommon.GetRankingsAndCountByCategoryAndRankingOrderParam = database.WiiSportsClubGetRankingsAndCountByCategoryAndRankingOrderParam
	rankingCommon.GetRankingsByMode = database.WiiSportsClubGetRankings
	rankingCommon.GetCommonData = database.WiiSportsClubGetCommonData
	rankingCommon.UploadCommonData = database.WiiSportsClubUploadCommonData
	rankingCommon.InsertRankingByPIDAndRankingScoreData = database.WiiSportsClubInsertRankingByPIDAndRankingScoreData

	datastoreProtocol := datastore.NewProtocol()
	SecureEndpoint.RegisterServiceProtocol(datastoreProtocol)
	datastoreCommon := common_datastore.NewCommonProtocol(datastoreProtocol)
	datastoreCommon.GetObjectInfosByDataStoreSearchParam = database.GetObjectInfosByDataStoreSearchParam
	datastoreCommon.InitializeObjectByPreparePostParam = database.InitializeObjectByPreparePostParam
	datastoreCommon.InitializeMetaBinary = database.InitializeMetaBinary
	datastoreCommon.OnAfterPostMetaBinary = func(_ nex.PacketInterface, param datastore_types.DataStorePreparePostParam) {
		fmt.Printf("[DataStore] PostMetaBinary type=%d slot=%d tags=%v metadata_bytes=%d\n",
			param.DataType, param.PersistenceInitParam.PersistenceSlotID, param.Tags, len(param.MetaBinary))
	}
	datastoreCommon.InitializeObjectRatingWithSlot = database.InitializeObjectRatingWithSlot
	datastoreCommon.GetObjectInfoByDataID = database.GetObjectInfoByDataID
	datastoreCommon.UpdateObjectPeriodByDataIDWithPassword = database.UpdateObjectPeriodByDataIDWithPassword
	datastoreCommon.UpdateObjectMetaBinaryByDataIDWithPassword = database.UpdateObjectMetaBinaryByDataIDWithPassword
	datastoreCommon.UpdateObjectDataTypeByDataIDWithPassword = database.UpdateObjectDataTypeByDataIDWithPassword
	datastoreCommon.GetObjectInfoByDataIDWithPassword = database.GetObjectInfoByDataIDWithPassword
	datastoreCommon.GetObjectInfoByPersistenceTargetWithPassword = database.GetObjectInfoByPersistenceTargetWithPassword
	datastoreProtocol.GetRatings = database.WiiSportsClubGetRatings
	// Required by DataStore::CompletePostObject (last step of the score
	// upload/attachment flow).
	datastoreCommon.GetObjectOwnerByDataID = database.GetObjectOwnerByDataID
	datastoreCommon.GetObjectSizeByDataID = database.GetObjectSizeByDataID
	datastoreCommon.UpdateObjectUploadCompletedByDataID = database.UpdateObjectUploadCompletedByDataID
	datastoreCommon.DeleteObjectByDataID = database.DeleteObjectByDataID
	database.LocalClubFixtures = os.Getenv("WSC_CLUB_FIXTURES") == "1"

	// DataStore::PreparePostObject (score-upload attachment) needs an
	// S3-compatible presigned-URL backend. Point PN_S3_ENDPOINT at any
	// S3-compatible service (self-hosted MinIO works well).
	s3Endpoint := os.Getenv("PN_S3_ENDPOINT")
	if s3Endpoint != "" {
		minioClient, err := minio.New(s3Endpoint, &minio.Options{
			Creds:  credentials.NewStaticV4(os.Getenv("PN_S3_ACCESS_KEY"), os.Getenv("PN_S3_SECRET_KEY"), ""),
			Secure: true,
		})
		if err != nil {
			globals.Logger.Errorf("[WiiSportsClub] Failed to create MinIO client: %s", err.Error())
		} else {
			s3Bucket := os.Getenv("PN_S3_BUCKET")
			if s3Bucket == "" {
				s3Bucket = "wiisportsclub-datastore"
			}
			// Create the bucket on first run so a fresh deployment just works.
			if exists, err := minioClient.BucketExists(context.Background(), s3Bucket); err != nil {
				globals.Logger.Errorf("[WiiSportsClub] S3 unreachable at %s: %s", s3Endpoint, err.Error())
			} else if !exists {
				if err := minioClient.MakeBucket(context.Background(), s3Bucket, minio.MakeBucketOptions{}); err != nil {
					globals.Logger.Errorf("[WiiSportsClub] could not create S3 bucket %s: %s", s3Bucket, err.Error())
				} else {
					globals.Logger.Successf("[WiiSportsClub] created S3 bucket %s", s3Bucket)
				}
			}
			datastoreCommon.S3Bucket = s3Bucket
			datastoreCommon.SetDataKeyBase("wiisportsclub")
			datastoreCommon.SetMinIOClient(minioClient)
			database.MinIOClient = minioClient
			database.S3Bucket = s3Bucket
		}
	} else {
		globals.Logger.Warning("[WiiSportsClub] PN_S3_ENDPOINT not set - DataStore::PreparePostObject will fail")
	}

	// NAT Traversal + matchmaking, stock common handlers.
	natTraversalProtocol := nat_traversal.NewProtocol()
	SecureEndpoint.RegisterServiceProtocol(natTraversalProtocol)
	natCommon := common_nat_traversal.NewCommonProtocol(natTraversalProtocol)
	// Diagnostics for P2P setup: who asks whom to probe, and what each side reports.
	natCommon.OnAfterRequestProbeInitiationExt = func(packet nex.PacketInterface, targets types.List[types.String], station types.String) {
		fmt.Printf("[NAT] RequestProbeInitiationExt from pid=%d targets=%v station=%s\n", uint64(packet.Sender().PID()), targets, string(station))
	}
	natCommon.OnAfterReportNATTraversalResult = func(packet nex.PacketInterface, cid types.UInt32, result types.Bool, rtt types.UInt32) {
		fmt.Printf("[NAT] ReportNATTraversalResult from pid=%d cid=%d result=%v rtt=%d\n", uint64(packet.Sender().PID()), uint32(cid), bool(result), uint32(rtt))
	}
	natCommon.OnAfterReportNATProperties = func(packet nex.PacketInterface, mapping types.UInt32, filtering types.UInt32, rtt types.UInt32) {
		fmt.Printf("[NAT] ReportNATProperties from pid=%d mapping=%d filtering=%d rtt=%d\n", uint64(packet.Sender().PID()), uint32(mapping), uint32(filtering), uint32(rtt))
	}

	matchMakingProtocol := matchmaking.NewProtocol()
	SecureEndpoint.RegisterServiceProtocol(matchMakingProtocol)
	commonMatchMakingProtocol := common_matchmaking.NewCommonProtocol(matchMakingProtocol)
	commonMatchMakingProtocol.SetManager(globals.MatchmakingManager)
	commonMatchMakingProtocol.OnAfterGetSessionURLs = func(packet nex.PacketInterface, gid types.UInt32) {
		fmt.Printf("[MM] GetSessionURLs pid=%d gid=%d\n", uint64(packet.Sender().PID()), uint32(gid))
	}

	matchMakingExtProtocol := matchmaking_ext.NewProtocol()
	SecureEndpoint.RegisterServiceProtocol(matchMakingExtProtocol)
	commonMatchMakingExtProtocol := common_matchmaking_ext.NewCommonProtocol(matchMakingExtProtocol)
	commonMatchMakingExtProtocol.SetManager(globals.MatchmakingManager)

	matchmakeExtensionProtocol := matchmake_extension.NewProtocol()
	SecureEndpoint.RegisterServiceProtocol(matchmakeExtensionProtocol)
	commonMatchmakeExtensionProtocol := common_matchmake_extension.NewCommonProtocol(matchmakeExtensionProtocol)
	commonMatchmakeExtensionProtocol.SetManager(globals.MatchmakingManager)
	// AutoMatchmakePostpone / AutoMatchmakeWithSearchCriteriaPostpone hard-fail
	// with Core::NotImplemented if these are left nil, even though there is
	// nothing to clean up. Pretendo's own reference server sets the same pair
	// of callbacks to no-ops.
	commonMatchmakeExtensionProtocol.CleanupMatchmakeSessionSearchCriterias = func(searchCriterias types.List[matchmaking_types.MatchmakeSessionSearchCriteria]) {}
	commonMatchmakeExtensionProtocol.CleanupSearchMatchmakeSession = func(matchmakeSession *matchmaking_types.MatchmakeSession) {}
}
