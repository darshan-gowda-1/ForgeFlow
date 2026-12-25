package main

import (
	"context"
	"encoding/json"
	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"net/http"
	"os"
	"strings"
	"time"
)

// Trusted issuer and explicit subject mapping. Providers never choose ForgeFlow roles.
type identity struct {
	Org   string `json:"org"`
	Role  string `json:"role"`
	Label string `json:"label"`
}

func (a *Engine) identityRoutes(mux *http.ServeMux) {
	issuer := os.Getenv("OIDC_ISSUER")
	mux.HandleFunc("GET /auth/config", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(M{"sso": issuer != ""})
	})
	mux.HandleFunc("POST /auth/logout", func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		a.tx(func(t *Tx) { t.exec("DELETE FROM login_sessions WHERE digest=?", digest(token)) })
		w.WriteHeader(204)
	})
	if issuer == "" {
		return
	}
	base := strings.TrimRight(os.Getenv("FORGE_PUBLIC_URL"), "/")
	if !strings.HasPrefix(base, "https://") || !strings.HasPrefix(issuer, "https://") {
		panic("OIDC requires HTTPS")
	}
	var allow map[string]identity
	unpack(os.Getenv("OIDC_USERS"), &allow)
	for _, u := range allow {
		if !valid.MatchString(u.Org) || !valid.MatchString(u.Label) || (u.Role != "operator" && u.Role != "viewer" && u.Role != "admin") {
			panic("invalid OIDC mapping")
		}
	}
	provider, err := oidc.NewProvider(context.Background(), issuer)
	must(err)
	cfg := oauth2.Config{ClientID: os.Getenv("OIDC_CLIENT_ID"), ClientSecret: os.Getenv("OIDC_CLIENT_SECRET"), RedirectURL: base + "/auth/callback", Endpoint: provider.Endpoint(), Scopes: []string{oidc.ScopeOpenID}}
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		panic("missing OIDC client settings")
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})
	cookie := func(w http.ResponseWriter, value string, age int) {
		http.SetCookie(w, &http.Cookie{Name: "__Host-forge-login", Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, Value: value, MaxAge: age})
	}
	mux.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
		secret := oauth2.GenerateVerifier()
		cookie(w, secret, 300)
		http.Redirect(w, r, cfg.AuthCodeURL(digest("state"+secret), oauth2.S256ChallengeOption(secret), oidc.Nonce(digest("nonce"+secret))), http.StatusFound)
	})
	mux.HandleFunc("GET /auth/callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		c, err := r.Cookie("__Host-forge-login")
		cookie(w, "", -1)
		deny := func() { http.Error(w, "Sign-in failed or account not authorized", 403) }
		if err != nil || len(c.Value) < 40 || r.URL.Query().Get("state") != digest("state"+c.Value) {
			deny()
			return
		}
		ctx, stop := context.WithTimeout(r.Context(), 12*time.Second)
		defer stop()
		tok, err := cfg.Exchange(ctx, r.URL.Query().Get("code"), oauth2.VerifierOption(c.Value))
		if err != nil {
			deny()
			return
		}
		jwt, _ := tok.Extra("id_token").(string)
		user, err := verifier.Verify(ctx, jwt)
		if err != nil || user.Nonce != digest("nonce"+c.Value) {
			deny()
			return
		}
		u, ok := allow[user.Subject]
		if !ok {
			deny()
			return
		}
		session := "ffs_" + uid() + uid()
		a.tx(func(t *Tx) {
			t.org = u.Org
			t.actor = u.Label
			t.exec("DELETE FROM login_sessions WHERE expires<=?", now())
			t.exec("INSERT INTO login_sessions(digest,org,role,label,expires) VALUES(?,?,?,?,?)", digest(session), u.Org, u.Role, u.Label, min(user.Expiry.UnixMilli(), now()+3600000))
			t.event("", "", "Signed in via OIDC")
		})
		http.Redirect(w, r, base+"/#key="+session, http.StatusFound)
	})
}
