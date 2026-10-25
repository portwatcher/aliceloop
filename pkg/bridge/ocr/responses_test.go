package ocr

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResponsesVisionSendsOnlyCropAndPreservesTextBounds(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input []struct {
				Content []struct {
					Type, Text string
					ImageURL   string `json:"image_url"`
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if r.URL.Path != "/responses" || len(body.Input) != 1 || len(body.Input[0].Content) != 2 {
			t.Error("incorrect OCR route/input")
			return
		}
		encoded := strings.TrimPrefix(body.Input[0].Content[1].ImageURL, "data:image/png;base64,")
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Error(err)
			return
		}
		crop, err := png.Decode(bytes.NewReader(data))
		if err != nil || crop.Bounds().Size() != image.Pt(40, 20) {
			t.Error("OCR sent full frame or incorrect crop")
		}
		if !strings.Contains(body.Input[0].Content[0].Text, "only the number") {
			t.Error("lost numeric OCR instructions")
		}
		w.Write([]byte(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":" 40 "}]}]}`))
	}))
	defer s.Close()
	v := Vision{BaseURL: s.URL, Model: "gpt-6-astra", API: "responses", ReasoningEffort: "low"}
	text, blocks, err := v.RecognizeROI(context.Background(), image.NewRGBA(image.Rect(0, 0, 100, 100)), [4]float64{.2, .3, .4, .2}, "ocr_number")
	if err != nil || text != "40" || len(blocks) != 1 || blocks[0].X != 20 || blocks[0].Y != 30 || blocks[0].W != 40 || blocks[0].H != 20 {
		t.Fatalf("OCR text=%q bounds=%+v err=%v", text, blocks, err)
	}
}
