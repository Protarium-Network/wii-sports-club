package database

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	datastore_types "github.com/PretendoNetwork/nex-protocols-go/v2/datastore/types"
	"github.com/minio/minio-go/v7"
)

// The club-info screen ("Infos sur les clubs") reads three kinds of DataStore
// objects the original operator published, found by tag (RPX strings
// "%s_base_rank", "%s_%03d_ave", "%s_%03d_vs_record"; <region> = eu/us/jp).
// The client copies a fixed number of bytes out of each body into global
// buffers, so the sizes below are exact (taken from the _NFTaskDS10* handlers
// at 0x25450a8 / 0x25451e0 / 0x2545318 and the buffer init at 0x2526ba8):
//
//	base_rank  3200 words = 12800 B   (100 blocks x 128 B, one per rank table)
//	ave        250 words  = 1000 B    (per-club statistics record)
//	vs_record  1700 words = 6800 B    (per-club versus record)
//
// Real content is not known yet, so objects are created lazily on first
// SearchObject with an all-zero body of the right size; that is enough for
// the game to consider the club data present.
var clubTagRe = regexp.MustCompile(`^(?:eu|us|jp)_(base_rank|[0-9]{3}_(ave|vs_record))$`)
var clubSeedMu sync.Mutex

// LocalClubFixtures enables deterministic club records in search results.
var LocalClubFixtures bool

const localClubFixturePrefix = "lan-fixture:"

func LocalClubFixtureSize(object datastore_types.DataStoreMetaInfo) int {
	tag, fixture := strings.CutPrefix(string(object.Name), localClubFixturePrefix)
	if !LocalClubFixtures || object.OwnerID != 0 || !fixture {
		return 0
	}
	size := clubObjectSize(tag)
	if size != int(object.Size) {
		return 0
	}
	return size
}

func clubObjectSize(tag string) int {
	m := clubTagRe.FindStringSubmatch(tag)
	switch {
	case m == nil:
		return 0
	case m[1] == "base_rank":
		return 12800
	case m[2] == "ave":
		return 1000
	default:
		return 6800
	}
}

// MinIOClient / S3Bucket / S3KeyBase are set by nex.StartSecureServer.
var (
	MinIOClient *minio.Client
	S3Bucket    string
	S3KeyBase   = "wiisportsclub"
)

// ensureClubObject creates the tagged object (row + zero body in S3) if it
// does not exist yet. Errors are logged, never returned: a failed seed just
// means the search answers "no results" like before.
func ensureClubObject(tag string) {
	size := clubObjectSize(tag)
	if size == 0 || (MinIOClient == nil && !LocalClubFixtures) {
		return
	}
	clubSeedMu.Lock()
	defer clubSeedMu.Unlock()
	var exists bool
	if err := Postgres.QueryRow(`SELECT EXISTS(SELECT 1 FROM datastore.objects WHERE deleted = false AND $1 = ANY(tags))`, tag).Scan(&exists); err != nil || exists {
		return
	}
	now := time.Now()
	if LocalClubFixtures {
		_, err := Postgres.Exec(`
			INSERT INTO datastore.objects (upload_completed, deleted, owner, size, name, data_type, meta_binary,
				permission, permission_recipients, delete_permission, delete_permission_recipients, flag, period,
				refer_data_id, tags, persistence_slot_id, extra_data, access_password, update_password, creation_date, update_date)
			VALUES (true, false, 0, $1, $3, 0, ''::bytea, 0, '{}', 3, '{}', 0, 65535, 0, ARRAY[$2]::text[], 0, '{}', 0, 0, $4, $4)`,
			size, tag, localClubFixturePrefix+tag, now)
		if err != nil {
			fmt.Printf("[ClubSeed] insert %s: %v\n", tag, err)
		}
		return
	}
	var dataID int64
	err := Postgres.QueryRow(`
		INSERT INTO datastore.objects (upload_completed, deleted, owner, size, name, data_type, meta_binary,
			permission, permission_recipients, delete_permission, delete_permission_recipients, flag, period,
			refer_data_id, tags, persistence_slot_id, extra_data, access_password, update_password, creation_date, update_date)
		VALUES (false, false, 0, $1, $2, 0, ''::bytea, 0, '{}', 3, '{}', 0, 65535, 0, ARRAY[$2]::text[], 0, '{}', 0, 0, $3, $3)
		RETURNING data_id`, size, tag, now).Scan(&dataID)
	if err != nil {
		fmt.Printf("[ClubSeed] insert %s: %v\n", tag, err)
		return
	}
	key := fmt.Sprintf("%s/%d.bin", S3KeyBase, dataID)
	if _, err := MinIOClient.PutObject(context.Background(), S3Bucket, key, bytes.NewReader(make([]byte, size)), int64(size),
		minio.PutObjectOptions{ContentType: "application/octet-stream"}); err != nil {
		fmt.Printf("[ClubSeed] upload %s: %v\n", key, err)
		Postgres.Exec(`UPDATE datastore.objects SET deleted = true WHERE data_id = $1`, dataID)
		return
	}
	Postgres.Exec(`UPDATE datastore.objects SET upload_completed = true WHERE data_id = $1`, dataID)
	fmt.Printf("[ClubSeed] created %s data_id=%d size=%d\n", tag, dataID, size)
}
