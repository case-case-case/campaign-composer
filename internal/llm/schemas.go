package llm

import (
	"bytes"
	"encoding/json"

	"campaigncomposer/internal/channel"
	"campaigncomposer/internal/segment"
)

// The JSON schemas of the two answers. Claude can only write JSON that follows
// them, but the API enforces no limits on numbers and texts, such as 1 to 365:
// the prompts name those, and the caller checks them.
var (
	segmentSchema = object(
		property{"is_campaign", booleanType},
		property{"conditions", listOf(schema{"anyOf": conditionSchemas()})},
		property{"unsupported", listOf(stringType)},
		property{"channels", listOf(oneOf(channel.All...))},
	)
	// The SMS comes first, so that the marketer sees the short text at once.
	messagesSchema = object(
		property{"sms_body", stringType},
		property{"email_subject", stringType},
		property{"email_body", stringType},
	)
)

type schema = map[string]any

var (
	stringType  = schema{"type": "string"}
	booleanType = schema{"type": "boolean"}
	integerType = schema{"type": "integer"}
)

// conditionFields are the fields of each kind of condition besides "kind". A test
// checks that the parser takes every choice in here, and knows no others.
var conditionFields = map[string][]property{
	segment.City{}.Kind():          {{"op", oneOf("in", "not_in")}, {"values", notEmpty(listOf(oneOf(segment.Cities...)))}},
	segment.Event{}.Kind():         {{"event", oneOf("cart_add", "purchase")}, {"did", booleanType}, {"within_days", integerType}},
	segment.AbandonedCart{}.Kind(): {{"within_days", integerType}},
	segment.PurchaseCount{}.Kind(): {{"op", oneOf("gte", "lte")}, {"value", integerType}, {"within_days", integerType}},
	segment.TotalSpent{}.Kind():    {{"op", oneOf("gte", "lte")}, {"amount_try", integerType}, {"within_days", integerType}},
	segment.SignedUp{}.Kind():      {{"op", oneOf("within", "before")}, {"days", integerType}},
}

// conditionSchemas has one object for each kind that the parser knows.
func conditionSchemas() []schema {
	var list []schema
	for _, kind := range segment.Kinds() {
		list = append(list, object(append([]property{{"kind", schema{"const": kind}}}, conditionFields[kind]...)...))
	}
	return list
}

func oneOf[T any](values ...T) schema { return schema{"type": "string", "enum": values} }

func listOf(items schema) schema { return schema{"type": "array", "items": items} }

// notEmpty asks for at least one item. The API takes no other limit for a list.
func notEmpty(list schema) schema {
	list["minItems"] = 1
	return list
}

// object describes an object that has exactly these properties.
func object(list ...property) schema {
	required := make([]string, len(list))
	for i, p := range list {
		required[i] = p.name
	}
	return schema{"type": "object", "properties": properties(list), "required": required, "additionalProperties": false}
}

type property struct {
	name   string
	schema schema
}

// properties keeps its order in JSON, which a map doesn't. Claude writes the
// fields of an answer in the order of the schema.
type properties []property

func (list properties) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	for i, p := range list {
		name, err := json.Marshal(p.name)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(p.schema)
		if err != nil {
			return nil, err
		}
		out.WriteByte("{,"[min(i, 1)])
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}
