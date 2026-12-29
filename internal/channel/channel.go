// Package channel names the ways a message can be sent.
package channel

// Channel is a delivery channel, spelled as it is stored in the database.
type Channel string

const (
	SMS   Channel = "sms"
	Email Channel = "email"
)

// All lists every channel.
var All = []Channel{SMS, Email}
