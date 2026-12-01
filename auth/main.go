package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/subtle"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

const (
	tokenTTL  = 24 * time.Hour
	jwtIssuer = "faceoff-auth"
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9_]{1,12}$`)

// reservedUsernames matches the server's AI bot names (app/bots.go) case-insensitively
// so players cannot register or impersonate bot names.
var reservedUsernames = map[string]bool{
	"waffle": true,
	"noodle": true,
	"pickle": true,
	"gizmo":  true,
	"bean":   true,
	"toast":  true,
	"kazoo":  true,
	"spork":  true,
}

func isReservedUsername(name string) bool {
	return reservedUsernames[strings.ToLower(name)]
}

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type authClaims struct {
	CSRF string `json:"csrf"`
	jwt.RegisteredClaims
}

func connectDB(dsn string) *sql.DB {
	var db *sql.DB
	var err error
	for i := 0; i < 30; i++ {
		db, err = sql.Open("postgres", dsn)
		if err == nil {
			err = db.Ping()
			if err == nil {
				break
			}
			db.Close()
		}
		log.Printf("waiting for postgres: %v", err)
		time.Sleep(time.Second)
	}
	if err != nil {
		log.Fatalf("could not connect to postgres: %v", err)
	}

	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS users (
			id SERIAL PRIMARY KEY,
			username TEXT UNIQUE NOT NULL,
			password_hash TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		);
		CREATE UNIQUE INDEX IF NOT EXISTS users_lower_username_idx ON users (LOWER(username));
	`)
	if err != nil {
		log.Fatalf("could not create users table: %v", err)
	}
	return db
}

// loadOrCreateKeys loads the RSA keypair from disk if present, or generates
// and persists a new 2048-bit keypair so sessions survive container restarts.
func loadOrCreateKeys(dir string) (*rsa.PrivateKey, *rsa.PublicKey, []byte) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		log.Fatalf("mkdir %s: %v", dir, err)
	}
	privPath := filepath.Join(dir, "private.pem")
	pubPath := filepath.Join(dir, "public.pem")

	privBytes, errPriv := os.ReadFile(privPath)
	pubBytes, errPub := os.ReadFile(pubPath)
	if errPriv == nil && errPub == nil {
		block, _ := pem.Decode(privBytes)
		if block == nil {
			log.Fatal("invalid private.pem")
		}
		priv, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			log.Fatalf("parse private.pem: %v", err)
		}
		return priv, &priv.PublicKey, pubBytes
	}

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		log.Fatalf("generate rsa key: %v", err)
	}
	privPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(priv),
	})
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		log.Fatalf("marshal public key: %v", err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "PUBLIC KEY",
		Bytes: pubDER,
	})

	if err := os.WriteFile(privPath, privPEM, 0o600); err != nil {
		log.Fatalf("write private.pem: %v", err)
	}
	if err := os.WriteFile(pubPath, pubPEM, 0o644); err != nil {
		log.Fatalf("write public.pem: %v", err)
	}
	log.Printf("generated new RSA keypair in %s", dir)
	return priv, &priv.PublicKey, pubPEM
}

func validPassword(pw string) bool {
	if len(pw) < 8 || len([]byte(pw)) > 72 {
		return false
	}
	var hasUpper, hasLower, hasDigit bool
	for _, ch := range pw {
		switch {
		case unicode.IsUpper(ch):
			hasUpper = true
		case unicode.IsLower(ch):
			hasLower = true
		case unicode.IsDigit(ch):
			hasDigit = true
		}
	}
	return hasUpper && hasLower && hasDigit
}

func randomCSRF() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func requireSameOrigin(c *gin.Context) bool {
	if c.GetHeader("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	if origin := c.GetHeader("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" || u.Host != c.Request.Host {
			return false
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return false
		}
		if c.GetHeader("X-Forwarded-Proto") == "https" && u.Scheme != "https" {
			return false
		}
	}
	return true
}

func requireJSON(c *gin.Context) bool {
	mediaType, _, err := mime.ParseMediaType(c.GetHeader("Content-Type"))
	return err == nil && mediaType == "application/json"
}

func setTokenCookie(c *gin.Context, value string, maxAge int) {
	secure := os.Getenv("COOKIE_SECURE") == "true" ||
		c.GetHeader("X-Forwarded-Proto") == "https" ||
		strings.HasPrefix(c.GetHeader("Origin"), "https://")
	cookie := &http.Cookie{
		Name:     "token",
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	}
	if maxAge < 0 {
		cookie.Expires = time.Unix(0, 0)
	}
	http.SetCookie(c.Writer, cookie)
}

func parseAuthToken(tokenStr string, pubKey *rsa.PublicKey) (*authClaims, error) {
	claims := &authClaims{}
	tok, err := jwt.ParseWithClaims(
		tokenStr,
		claims,
		func(t *jwt.Token) (any, error) {
			if t.Method.Alg() != jwt.SigningMethodRS256.Alg() {
				return nil, errors.New("unexpected signing method")
			}
			return pubKey, nil
		},
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithIssuer(jwtIssuer),
		jwt.WithExpirationRequired(),
	)
	if err != nil || !tok.Valid || claims.Subject == "" {
		return nil, errors.New("invalid token")
	}
	return claims, nil
}

func buildDSN() string {
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		return dsn
	}
	host := os.Getenv("DB_HOST")
	port := os.Getenv("DB_PORT")
	user := os.Getenv("DB_USER")
	pass := os.Getenv("DB_PASSWORD")
	name := os.Getenv("DB_NAME")
	if host == "" || user == "" || pass == "" || name == "" {
		log.Fatal("database configuration missing: set DATABASE_URL or DB_HOST/DB_USER/DB_PASSWORD/DB_NAME")
	}
	if port == "" {
		port = "5432"
	}
	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, pass),
		Host:     host + ":" + port,
		Path:     name,
		RawQuery: "sslmode=disable",
	}
	return u.String()
}

func main() {
	dsn := buildDSN()
	keyDir := os.Getenv("KEY_DIR")
	if keyDir == "" {
		keyDir = "/keys"
	}

	db := connectDB(dsn)
	defer db.Close()

	privKey, pubKey, pubPEM := loadOrCreateKeys(keyDir)
	dummyHash, err := bcrypt.GenerateFromPassword([]byte("DummyPass123!"), bcrypt.DefaultCost)
	if err != nil {
		log.Fatalf("dummy bcrypt hash: %v", err)
	}

	r := newAuthRouter(db, privKey, pubKey, pubPEM, dummyHash)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("Auth server listening on :%s", port)
	log.Fatal(r.Run(":" + port))
}

func newAuthRouter(db *sql.DB, privKey *rsa.PrivateKey, pubKey *rsa.PublicKey, pubPEM []byte, dummyHash []byte) *gin.Engine {
	r := gin.Default()
	r.SetTrustedProxies(nil)

	r.POST("/register", func(c *gin.Context) {
		if !requireSameOrigin(c) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Cross-site request rejected"})
			return
		}
		if !requireJSON(c) {
			c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": "Content-Type must be application/json"})
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)

		var req credentials
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON body"})
			return
		}
		if !usernameRe.MatchString(req.Username) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Username must be 1-12 letters, numbers, or underscores"})
			return
		}
		if isReservedUsername(req.Username) {
			c.JSON(http.StatusConflict, gin.H{"error": "Username already exists"})
			return
		}
		if !validPassword(req.Password) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Password must be 8-72 bytes with uppercase, lowercase, and a number"})
			return
		}

		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not hash password"})
			return
		}

		_, err = db.Exec("INSERT INTO users (username, password_hash) VALUES ($1, $2)", req.Username, string(hash))
		if err != nil {
			var pqErr *pq.Error
			if errors.As(err, &pqErr) && pqErr.Code == "23505" {
				c.JSON(http.StatusConflict, gin.H{"error": "Username already exists"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
			return
		}

		c.JSON(http.StatusCreated, gin.H{"username": req.Username})
	})

	r.POST("/login", func(c *gin.Context) {
		if !requireSameOrigin(c) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Cross-site request rejected"})
			return
		}
		if !requireJSON(c) {
			c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": "Content-Type must be application/json"})
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)

		var req credentials
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON body"})
			return
		}
		if !usernameRe.MatchString(req.Username) || req.Password == "" || len([]byte(req.Password)) > 72 {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid username or password"})
			return
		}

		var hash string
		err := db.QueryRow("SELECT password_hash FROM users WHERE username = $1", req.Username).Scan(&hash)
		if errors.Is(err, sql.ErrNoRows) {
			// Run a dummy bcrypt check so missing usernames do not leak via timing.
			_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(req.Password))
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid username or password"})
			return
		}
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Database error"})
			return
		}

		if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)); err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid username or password"})
			return
		}

		csrf, err := randomCSRF()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not generate CSRF token"})
			return
		}

		now := time.Now()
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, authClaims{
			CSRF: csrf,
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    jwtIssuer,
				Subject:   req.Username,
				IssuedAt:  jwt.NewNumericDate(now),
				ExpiresAt: jwt.NewNumericDate(now.Add(tokenTTL)),
			},
		})
		signed, err := tok.SignedString(privKey)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not sign token"})
			return
		}

		setTokenCookie(c, signed, int(tokenTTL.Seconds()))
		c.JSON(http.StatusOK, gin.H{"username": req.Username, "csrfToken": csrf})
	})

	r.POST("/logout", func(c *gin.Context) {
		if !requireSameOrigin(c) {
			c.JSON(http.StatusForbidden, gin.H{"error": "Cross-site request rejected"})
			return
		}
		tokenStr, err := c.Cookie("token")
		if err != nil || tokenStr == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Not logged in"})
			return
		}
		claims, err := parseAuthToken(tokenStr, pubKey)
		if err != nil || claims.CSRF == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid session"})
			return
		}
		gotCSRF := c.GetHeader("X-CSRF-Token")
		if gotCSRF == "" || subtle.ConstantTimeCompare([]byte(gotCSRF), []byte(claims.CSRF)) != 1 {
			c.JSON(http.StatusForbidden, gin.H{"error": "Invalid CSRF token"})
			return
		}

		setTokenCookie(c, "", -1)
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	r.GET("/me", func(c *gin.Context) {
		tokenStr, err := c.Cookie("token")
		if err != nil || tokenStr == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"authenticated": false})
			return
		}
		claims, err := parseAuthToken(tokenStr, pubKey)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"authenticated": false})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"authenticated": true,
			"username":      claims.Subject,
			"csrfToken":     claims.CSRF,
		})
	})

	// Internal endpoint: app fetches this once on startup to verify JWTs independently.
	r.GET("/public-key", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/plain; charset=utf-8", pubPEM)
	})

	return r
}
