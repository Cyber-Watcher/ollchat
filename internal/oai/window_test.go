package oai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// Ответы TabbyAPI сняты на Spark (этап 136): в списке — каталоги весов, окно
// есть только у загруженного, а имя, под которым он отвечает, и окно запуска
// названы в /v1/model.
func TestModelsWindowFromLoaded(t *testing.T) {
	const list = `{"data":[{"id":"other","max_model_len":null,"meta":{"n_ctx":null,"n_ctx_train":262144}},` +
		`{"id":"dir","max_model_len":65536}]}`
	const loaded = `{"id":"m","parameters":{"max_seq_len":65536,"cache_size":65536}}`
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, list)
		case "/v1/model":
			_, _ = io.WriteString(w, loaded)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()
	got, err := New(ts.URL, "", 0, 0, 0, nil).Models(context.Background())
	want := []Model{{ID: "other"}, {ID: "dir", ContextLength: 65536}, {ID: "m", ContextLength: 65536}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("модели %+v, ошибка %v; ждали %+v", got, err, want)
	}
}
