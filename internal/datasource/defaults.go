package datasource

import "time"

// DefaultSyncSchedule is daily at 02:00 Beijing time, with seconds included.
const DefaultSyncSchedule = "0 0 2 * * *"

// SyncLocation is independent of the host TZ and available in minimal images.
// Beijing has used UTC+08:00 without daylight saving since 1991.
var SyncLocation = time.FixedZone("Asia/Shanghai", 8*60*60)
