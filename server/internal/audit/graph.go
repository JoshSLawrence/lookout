package audit

import (
	"time"

	"github.com/JoshSLawrence/lookout-v3/server/internal/azure"
)

// GraphDetails adds to d, the details of an entry about a failure, what
// Microsoft Graph said of it, if ge isn't nil: graphStatus, and graphCode,
// graphMessage, graphRequestId, graphClientRequestId and graphDate if Graph's
// answer had them, as azure.GraphError keeps them, and graphMessageWithheld if
// it had a message that Lookout withheld. RotationFailed and
// ConnectionRotationFailed have them when Graph refused a call.
func GraphDetails(d map[string]any, ge *azure.GraphError) {
	if ge == nil {
		return
	}
	d["graphStatus"] = ge.Status
	for k, v := range map[string]string{
		"graphCode": ge.Code, "graphMessage": ge.Message, "graphRequestId": ge.RequestID, "graphClientRequestId": ge.ClientRequestID,
	} {
		if v != "" {
			d[k] = v
		}
	}
	if ge.Withheld {
		d["graphMessageWithheld"] = true
	}
	if ge.Date != nil {
		d["graphDate"] = ge.Date.UTC().Format(time.RFC3339)
	}
}
