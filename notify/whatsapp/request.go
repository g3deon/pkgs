package whatsapp

import (
	"encoding/json"
	"strconv"

	"go.g3deon.com/pkgs/notify"
)

// The types below are the Cloud API's JSON, written with encoding/json so no text is ever spliced
// into it by hand. A field is left out (omitempty) only where Meta's documentation leaves it out.

type request struct {
	MessagingProduct string   `json:"messaging_product"`
	RecipientType    string   `json:"recipient_type"`
	To               string   `json:"to"`
	Type             string   `json:"type"`
	Template         template `json:"template"`
}

type template struct {
	Name       string      `json:"name"`
	Language   language    `json:"language"`
	Components []component `json:"components,omitempty"`
}

type language struct {
	Code string `json:"code"`
}

type component struct {
	Type       string      `json:"type"`
	SubType    string      `json:"sub_type,omitempty"`
	Index      string      `json:"index,omitempty"` // a decimal string, as Meta documents it
	Parameters []parameter `json:"parameters"`
}

type parameter struct {
	Type          string `json:"type"`
	ParameterName string `json:"parameter_name,omitempty"` // named parameters only
	Text          string `json:"text"`
}

// encode is the request body of msg. msg has been validated, so the body, the parameters and the
// buttons are within the core's bounds.
func encode(msg notify.Template) ([]byte, error) {
	r := request{
		MessagingProduct: "whatsapp",
		RecipientType:    "individual",
		To:               msg.To,
		Type:             "template",
		Template: template{
			Name:     msg.Name,
			Language: language{Code: msg.Language},
		},
	}
	if len(msg.Body) > 0 {
		params := make([]parameter, len(msg.Body))
		for i, p := range msg.Body {
			params[i] = parameter{Type: "text", ParameterName: p.Name, Text: p.Text}
		}
		r.Template.Components = append(r.Template.Components, component{Type: "body", Parameters: params})
	}
	for _, b := range msg.Buttons {
		r.Template.Components = append(r.Template.Components, component{
			Type:       "button",
			SubType:    "url",
			Index:      strconv.Itoa(b.Index),
			Parameters: []parameter{{Type: "text", Text: b.Text}},
		})
	}
	return json.Marshal(r)
}
