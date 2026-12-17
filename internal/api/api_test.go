package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetUser(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user" {
			http.NotFound(w, r)
			return
		}
		switch r.Header.Get("Authorization") {
		case "Bearer good":
			w.Write([]byte(`{"id":"42","username":"curator","displayName":"C"}`))
		case "Bearer badid":
			w.Write([]byte(`{"id":"../x","username":"curator"}`))
		default:
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"code":40100,"msg":"Unauthorized"}`))
		}
	}))
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, AccessToken: "good"}
	u, err := c.GetUser(context.Background())
	if err != nil || u.ID != "42" || u.Username != "curator" {
		t.Fatalf("GetUser = %+v, %v", u, err)
	}

	c.AccessToken = "bad"
	_, err = c.GetUser(context.Background())
	if !IsUnauthorized(err) {
		t.Fatalf("GetUser with a bad token = %v", err)
	}
	if e := err.(*Error); e.Code != 40100 || e.Message != "Unauthorized" {
		t.Fatalf("error = %+v", e)
	}

	c.AccessToken = "badid"
	if _, err := c.GetUser(context.Background()); err == nil || IsUnauthorized(err) {
		t.Fatalf("GetUser with an invalid ID = %v", err)
	}
}

func TestGetNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		w.Write([]byte("upstream down"))
	}))
	defer srv.Close()
	resp, err := (&Client{BaseURL: srv.URL}).Get(context.Background(), "/x")
	if err == nil || IsUnauthorized(err) || resp == nil || string(resp.Body) != "upstream down" {
		t.Fatalf("Get = %+v, %v", resp, err)
	}
	if _, err := (&Client{BaseURL: srv.URL}).Get(context.Background(), "x"); err == nil {
		t.Fatal("Get with a relative path succeeded")
	}
}
