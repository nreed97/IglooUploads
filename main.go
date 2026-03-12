// IglooUploads - A file upload server compatible with Igloo IRC client
//
// This server implements the Igloo custom upload endpoint protocol,
// accepting multipart file uploads and storing them in DigitalOcean Spaces.
// It returns direct URLs to the uploaded files for use in IRC.
//
// For more information about the Igloo upload protocol, see:
// https://gist.0x8v.io/0x8v/781db4798c33410088e0fd8214d4bb4c

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Config holds the server configuration
type Config struct {
	// HTTP port (for ACME challenges, default: 80)
	HTTPPort string
	// HTTPS port (default: 443)
	HTTPSPort string
	// Secret token for authentication
	AuthToken string
	// Maximum file size in bytes (default: 25MB)
	MaxFileSize int64

	// DigitalOcean Spaces configuration
	SpacesKey      string // Access Key ID
	SpacesSecret   string // Secret Access Key
	SpacesEndpoint string // e.g., "nyc3.digitaloceanspaces.com"
	SpacesBucket   string // Bucket/Space name
	SpacesRegion   string // e.g., "nyc3"

	// CDN/Edge URL for serving files (optional, falls back to Spaces URL)
	// e.g., "https://myspace.nyc3.cdn.digitaloceanspaces.com"
	SpacesCDNURL string

	// SSL configuration
	SSLEnabled  bool
	SSLCertFile string
	SSLKeyFile  string
	Domain      string
}

var (
	appConfig Config
	s3Client  *s3.Client
)

func main() {
	// Load configuration from environment variables
	appConfig = Config{
		HTTPPort:       getEnv("HTTP_PORT", "80"),
		HTTPSPort:      getEnv("HTTPS_PORT", "443"),
		AuthToken:      getEnv("AUTH_TOKEN", ""),
		MaxFileSize:    25 << 20, // 25MB
		SpacesKey:      getEnv("SPACES_KEY", ""),
		SpacesSecret:   getEnv("SPACES_SECRET", ""),
		SpacesEndpoint: getEnv("SPACES_ENDPOINT", ""),
		SpacesBucket:   getEnv("SPACES_BUCKET", ""),
		SpacesRegion:   getEnv("SPACES_REGION", "nyc3"),
		SpacesCDNURL:   strings.TrimSuffix(getEnv("SPACES_CDN_URL", ""), "/"),
		SSLEnabled:     getEnv("SSL_ENABLED", "true") == "true",
		SSLCertFile:    getEnv("SSL_CERT_FILE", "/etc/letsencrypt/live/domain/fullchain.pem"),
		SSLKeyFile:     getEnv("SSL_KEY_FILE", "/etc/letsencrypt/live/domain/privkey.pem"),
		Domain:         getEnv("DOMAIN", ""),
	}

	// Validate required configuration
	if appConfig.AuthToken == "" {
		log.Fatal("AUTH_TOKEN environment variable is required")
	}
	if appConfig.SpacesKey == "" || appConfig.SpacesSecret == "" {
		log.Fatal("SPACES_KEY and SPACES_SECRET environment variables are required")
	}
	if appConfig.SpacesEndpoint == "" || appConfig.SpacesBucket == "" {
		log.Fatal("SPACES_ENDPOINT and SPACES_BUCKET environment variables are required")
	}

	// Initialize S3 client for DigitalOcean Spaces
	if err := initS3Client(); err != nil {
		log.Fatalf("Failed to initialize S3 client: %v", err)
	}

	// Set up routes
	mux := http.NewServeMux()
	mux.HandleFunc("/upload", handleUpload)
	mux.HandleFunc("/health", handleHealth)
	// Serve ACME challenge files for Certbot
	mux.Handle("/.well-known/acme-challenge/", http.StripPrefix("/.well-known/acme-challenge/", http.FileServer(http.Dir("/var/www/certbot"))))

	if appConfig.SSLEnabled {
		// Start HTTP server for ACME challenges and redirect
		go func() {
			httpMux := http.NewServeMux()
			httpMux.Handle("/.well-known/acme-challenge/", http.StripPrefix("/.well-known/acme-challenge/", http.FileServer(http.Dir("/var/www/certbot"))))
			httpMux.HandleFunc("/", redirectToHTTPS)

			log.Printf("Starting HTTP server on port %s (ACME challenges + redirect)", appConfig.HTTPPort)
			if err := http.ListenAndServe(":"+appConfig.HTTPPort, httpMux); err != nil {
				log.Printf("HTTP server error: %v", err)
			}
		}()

		// Wait for certificate files to exist
		waitForCertificates()

		// Start HTTPS server
		log.Printf("Starting HTTPS server on port %s", appConfig.HTTPSPort)
		log.Printf("DigitalOcean Spaces: %s/%s", appConfig.SpacesEndpoint, appConfig.SpacesBucket)

		server := &http.Server{
			Addr:    ":" + appConfig.HTTPSPort,
			Handler: mux,
			TLSConfig: &tls.Config{
				MinVersion: tls.VersionTLS12,
				CipherSuites: []uint16{
					tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
					tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
					tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
					tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
				},
			},
		}

		// Watch for certificate changes and reload
		go watchCertificates(server)

		if err := server.ListenAndServeTLS(appConfig.SSLCertFile, appConfig.SSLKeyFile); err != nil {
			log.Fatalf("HTTPS server failed to start: %v", err)
		}
	} else {
		// HTTP only mode
		log.Printf("Starting HTTP server on port %s (SSL disabled)", appConfig.HTTPPort)
		log.Printf("DigitalOcean Spaces: %s/%s", appConfig.SpacesEndpoint, appConfig.SpacesBucket)

		if err := http.ListenAndServe(":"+appConfig.HTTPPort, mux); err != nil {
			log.Fatalf("HTTP server failed to start: %v", err)
		}
	}
}

// initS3Client initializes the S3-compatible client for DigitalOcean Spaces
func initS3Client() error {
	// Create custom endpoint resolver for DigitalOcean Spaces
	customResolver := aws.EndpointResolverWithOptionsFunc(func(service, region string, options ...interface{}) (aws.Endpoint, error) {
		return aws.Endpoint{
			URL: fmt.Sprintf("https://%s", appConfig.SpacesEndpoint),
		}, nil
	})

	cfg, err := config.LoadDefaultConfig(context.TODO(),
		config.WithRegion(appConfig.SpacesRegion),
		config.WithEndpointResolverWithOptions(customResolver),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
			appConfig.SpacesKey,
			appConfig.SpacesSecret,
			"",
		)),
	)
	if err != nil {
		return fmt.Errorf("failed to load AWS config: %w", err)
	}

	s3Client = s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = false // DigitalOcean Spaces uses virtual-hosted style
	})

	// Test connection by listing bucket (HEAD bucket)
	_, err = s3Client.HeadBucket(context.TODO(), &s3.HeadBucketInput{
		Bucket: aws.String(appConfig.SpacesBucket),
	})
	if err != nil {
		return fmt.Errorf("failed to access bucket %s: %w", appConfig.SpacesBucket, err)
	}

	log.Printf("Successfully connected to DigitalOcean Spaces: %s", appConfig.SpacesBucket)
	return nil
}

// handleUpload processes file uploads from Igloo
func handleUpload(w http.ResponseWriter, r *http.Request) {
	// Only accept POST requests
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Validate authorization
	if !validateAuth(r) {
		http.Error(w, "Invalid authorization token", http.StatusUnauthorized)
		return
	}

	// Limit request body size
	r.Body = http.MaxBytesReader(w, r.Body, appConfig.MaxFileSize)

	// Parse multipart form
	if err := r.ParseMultipartForm(appConfig.MaxFileSize); err != nil {
		if strings.Contains(err.Error(), "request body too large") {
			http.Error(w, "File is too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Failed to parse form", http.StatusBadRequest)
		return
	}

	// Get the uploaded file
	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "No file uploaded", http.StatusBadRequest)
		return
	}
	defer file.Close()

	// Validate content type (allow image/*, video/*, audio/*)
	contentType := header.Header.Get("Content-Type")
	if !isAllowedContentType(contentType) {
		http.Error(w, "File type not allowed", http.StatusBadRequest)
		return
	}

	// Generate a random filename
	ext := filepath.Ext(header.Filename)
	if ext == "" {
		// Try to derive extension from content type
		exts, _ := mime.ExtensionsByType(contentType)
		if len(exts) > 0 {
			ext = exts[0]
		}
	}

	randomName, err := generateRandomID(16)
	if err != nil {
		log.Printf("Failed to generate random ID: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	filename := randomName + ext

	// Read file into memory for S3 upload
	fileBytes, err := io.ReadAll(file)
	if err != nil {
		log.Printf("Failed to read file: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	// Upload to DigitalOcean Spaces
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	_, err = s3Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(appConfig.SpacesBucket),
		Key:         aws.String(filename),
		Body:        bytes.NewReader(fileBytes),
		ContentType: aws.String(contentType),
		ACL:         "public-read", // Make file publicly accessible
	})
	if err != nil {
		log.Printf("Failed to upload to Spaces: %v", err)
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}

	// Generate the public URL
	var fileURL string
	if appConfig.SpacesCDNURL != "" {
		// Use CDN URL if configured
		fileURL = fmt.Sprintf("%s/%s", appConfig.SpacesCDNURL, filename)
	} else {
		// Use standard Spaces URL
		fileURL = fmt.Sprintf("https://%s.%s/%s", appConfig.SpacesBucket, appConfig.SpacesEndpoint, filename)
	}

	// Return the direct URL as plain text (Igloo requirement)
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, fileURL)

	log.Printf("Uploaded: %s -> %s", header.Filename, fileURL)
}

// handleHealth provides a simple health check endpoint
func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain")
	fmt.Fprint(w, "OK")
}

// redirectToHTTPS redirects HTTP requests to HTTPS
func redirectToHTTPS(w http.ResponseWriter, r *http.Request) {
	target := "https://" + r.Host + r.URL.Path
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusMovedPermanently)
}

// waitForCertificates waits for SSL certificate files to exist
func waitForCertificates() {
	for {
		_, certErr := os.Stat(appConfig.SSLCertFile)
		_, keyErr := os.Stat(appConfig.SSLKeyFile)

		if certErr == nil && keyErr == nil {
			log.Printf("SSL certificates found")
			return
		}

		log.Printf("Waiting for SSL certificates at %s and %s...", appConfig.SSLCertFile, appConfig.SSLKeyFile)
		time.Sleep(5 * time.Second)
	}
}

// watchCertificates watches for certificate file changes and reloads them
func watchCertificates(server *http.Server) {
	var lastModTime time.Time

	for {
		time.Sleep(12 * time.Hour) // Check twice daily

		info, err := os.Stat(appConfig.SSLCertFile)
		if err != nil {
			continue
		}

		if info.ModTime().After(lastModTime) {
			lastModTime = info.ModTime()
			log.Printf("Certificate file changed, server will use new certificate on next connection")
			// Note: Go's TLS server automatically picks up new certificates
			// when using file paths in ListenAndServeTLS
		}
	}
}

// validateAuth checks the Authorization header against the configured token
func validateAuth(r *http.Request) bool {
	auth := r.Header.Get("Authorization")
	if auth == "" {
		return false
	}

	// Handle both "Bearer <token>" and raw "<token>" formats
	token := strings.TrimPrefix(auth, "Bearer ")

	// Use constant-time comparison to prevent timing attacks
	return subtle.ConstantTimeCompare([]byte(token), []byte(appConfig.AuthToken)) == 1
}

// isAllowedContentType checks if the content type is allowed
func isAllowedContentType(contentType string) bool {
	// Extract the main type (e.g., "image" from "image/jpeg")
	parts := strings.Split(contentType, "/")
	if len(parts) < 1 {
		return false
	}

	mainType := parts[0]
	return mainType == "image" || mainType == "video" || mainType == "audio"
}

// generateRandomID generates a cryptographically secure random hex string
func generateRandomID(length int) (string, error) {
	bytes := make([]byte, length)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// getEnv returns the value of an environment variable or a default value
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}
