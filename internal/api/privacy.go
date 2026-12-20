package api

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
	"os"
	"strings"
)

//go:embed privacy/*.html
var policyFiles embed.FS

var policyPages = map[string]*template.Template{
	"ru": template.Must(template.ParseFS(policyFiles, "privacy/layout.html", "privacy/ru.html")),
	"en": template.Must(template.ParseFS(policyFiles, "privacy/layout.html", "privacy/en.html")),
}

func privacyPolicy(w http.ResponseWriter, r *http.Request) {
	lang := r.PathValue("lang")
	page, ok := policyPages[lang]
	if !ok {
		http.NotFound(w, r)
		return
	}
	operator := strings.TrimSpace(os.Getenv("PRIVACY_OPERATOR"))
	if operator == "" {
		operator = "SHASTI"
	}
	var html bytes.Buffer
	if err := page.ExecuteTemplate(&html, "layout.html", struct{ Lang, Operator string }{lang, operator}); err != nil {
		http.Error(w, "Unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", lang)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = w.Write(html.Bytes())
}
