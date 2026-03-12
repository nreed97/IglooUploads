# IglooUploads

A lightweight, Docker-ready file upload server compatible with the [Igloo IRC client](https://apps.apple.com/app/igloo-irc/id1078152479) for iOS. Files are stored in DigitalOcean Spaces with native SSL support via Let's Encrypt.

## Overview

IglooUploads implements the Igloo custom upload endpoint protocol. When you share an image or file from Igloo, it uploads to this server, stores the file in DigitalOcean Spaces, and returns a direct URL that gets pasted into your IRC chat.

### Features

- **DigitalOcean Spaces Storage** - Files stored in S3-compatible object storage
- **Native SSL** - Automatic HTTPS via Let's Encrypt/Certbot
- **Minimal Image** - Multi-stage Docker build (~20MB)
- **Secure** - Constant-time token comparison, no local file storage
- **CDN Support** - Optional DigitalOcean CDN for faster delivery
- **Auto-Renewal** - Certificates automatically renewed

## Architecture

```
┌──────────┐     HTTPS      ┌─────────────────┐     S3 API      ┌────────────────┐
│  Igloo   │ ─────────────> │  IglooUploads   │ ─────────────> │ DO Spaces      │
│  Client  │                │  (this server)  │                │ (file storage) │
└──────────┘                └─────────────────┘                └────────────────┘
                                    │                                  │
                                    │                                  │
                                    └──── Returns direct URL ──────────┘
                                          https://bucket.nyc3.cdn.digitaloceanspaces.com/file.jpg
```

## Prerequisites

1. **A server** with Docker and Docker Compose installed
2. **A domain name** pointing to your server's IP address
3. **A DigitalOcean Space** (or any S3-compatible storage)
4. **Ports 80 and 443** open on your firewall

## Quick Start

### 1. Clone the Repository

```bash
git clone https://github.com/yourusername/IglooUploads.git
cd IglooUploads
```

### 2. Create DigitalOcean Space

1. Go to [DigitalOcean Control Panel](https://cloud.digitalocean.com/spaces)
2. Create a new Space (e.g., `my-uploads` in `nyc3`)
3. Go to **API > Spaces Keys** and generate a new key
4. Note your Access Key and Secret Key

### 3. Configure Environment

```bash
# Copy the example configuration
cp .env.example .env

# Generate a secure authentication token
echo "AUTH_TOKEN=$(openssl rand -hex 32)" >> .env

# Edit the configuration
nano .env
```

Required settings in `.env`:

```bash
# Your domain
DOMAIN=uploads.example.com
CERTBOT_EMAIL=you@example.com

# Authentication token (also used in Igloo)
AUTH_TOKEN=your-generated-token

# DigitalOcean Spaces credentials
SPACES_KEY=your-access-key
SPACES_SECRET=your-secret-key
SPACES_ENDPOINT=nyc3.digitaloceanspaces.com
SPACES_BUCKET=your-space-name
SPACES_REGION=nyc3

# Optional: Enable CDN for faster delivery
SPACES_CDN_URL=https://your-space-name.nyc3.cdn.digitaloceanspaces.com
```

### 4. Obtain SSL Certificate

Before starting the main application, obtain your SSL certificate:

```bash
# Make the script executable
chmod +x init-ssl.sh

# Run the SSL initialization
./init-ssl.sh
```

This script will:
1. Start a temporary server on port 80
2. Request a certificate from Let's Encrypt
3. Store the certificate for the main application

### 5. Start the Application

```bash
docker-compose up -d
```

### 6. Configure Igloo

In Igloo, go to **Settings > Uploads** and configure:

| Field | Value |
|-------|-------|
| **Service** | `Custom` |
| **URL** | `https://uploads.example.com/upload` |
| **File Param** | `file` |
| **Auth Header** | Your `AUTH_TOKEN` value |

## Configuration Reference

### Environment Variables

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `AUTH_TOKEN` | Yes | - | Secret token for authentication |
| `DOMAIN` | Yes | - | Your domain name |
| `CERTBOT_EMAIL` | Yes | - | Email for Let's Encrypt notifications |
| `SPACES_KEY` | Yes | - | DigitalOcean Spaces access key |
| `SPACES_SECRET` | Yes | - | DigitalOcean Spaces secret key |
| `SPACES_ENDPOINT` | Yes | - | Spaces endpoint (e.g., `nyc3.digitaloceanspaces.com`) |
| `SPACES_BUCKET` | Yes | - | Your Space name |
| `SPACES_REGION` | No | `nyc3` | Spaces region |
| `SPACES_CDN_URL` | No | - | CDN URL for file delivery |
| `SSL_ENABLED` | No | `true` | Enable HTTPS |
| `HTTP_PORT` | No | `80` | HTTP port (for ACME challenges) |
| `HTTPS_PORT` | No | `443` | HTTPS port |

### DigitalOcean Spaces Regions

| Region | Endpoint |
|--------|----------|
| New York 3 | `nyc3.digitaloceanspaces.com` |
| San Francisco 3 | `sfo3.digitaloceanspaces.com` |
| Amsterdam 3 | `ams3.digitaloceanspaces.com` |
| Singapore 1 | `sgp1.digitaloceanspaces.com` |
| Frankfurt 1 | `fra1.digitaloceanspaces.com` |

## API Endpoints

### `POST /upload`

Upload a file. Returns the direct DigitalOcean Spaces URL as plain text.

**Headers:**
- `Authorization: Bearer <token>` or `Authorization: <token>`
- `Content-Type: multipart/form-data`

**Form Fields:**
- `file`: The file to upload

**Response:**
- `200 OK`: Plain text URL to the uploaded file
- `401 Unauthorized`: Invalid or missing token
- `400 Bad Request`: No file or invalid file type
- `413 Request Entity Too Large`: File exceeds 25MB limit

**Example:**
```bash
curl -X POST \
  -H "Authorization: Bearer your-secret-token" \
  -F "file=@photo.jpg" \
  https://uploads.example.com/upload

# Response: https://your-space.nyc3.cdn.digitaloceanspaces.com/a1b2c3d4.jpg
```

### `GET /health`

Health check endpoint. Returns `OK` with status 200.

## Operations

### View Logs

```bash
# All services
docker-compose logs -f

# Just the upload server
docker-compose logs -f igloo-uploads
```

### Manual Certificate Renewal

Certificates are automatically renewed by the `certbot-renew` container. To manually trigger renewal:

```bash
docker-compose run --rm certbot-renew certbot renew
```

### Restart Services

```bash
docker-compose restart
```

### Update Application

```bash
git pull
docker-compose build
docker-compose up -d
```

### Stop Everything

```bash
docker-compose down
```

### Remove All Data (including certificates)

```bash
docker-compose down -v
```

## Enabling CDN

For faster file delivery, enable the DigitalOcean CDN:

1. Go to your Space in the DigitalOcean Control Panel
2. Click **Settings** > **Enable CDN**
3. Choose your CDN configuration
4. Update `.env` with the CDN URL:

```bash
SPACES_CDN_URL=https://your-space-name.nyc3.cdn.digitaloceanspaces.com
```

5. Restart the application:

```bash
docker-compose restart igloo-uploads
```

## Troubleshooting

### SSL Certificate Issues

**Certificate not obtained:**
```bash
# Check if domain points to your server
dig +short your-domain.com

# Check if port 80 is accessible
curl -I http://your-domain.com/.well-known/acme-challenge/test

# Re-run SSL initialization
./init-ssl.sh
```

**Certificate expired:**
```bash
# Force renewal
docker-compose run --rm certbot-renew certbot renew --force-renewal
docker-compose restart igloo-uploads
```

### DigitalOcean Spaces Issues

**"Failed to access bucket":**
- Verify `SPACES_KEY` and `SPACES_SECRET` are correct
- Check that the bucket exists and is in the correct region
- Ensure the Spaces key has read/write permissions

**Files upload but URLs don't work:**
- Verify Space is set to allow public file listing (or individual files are public)
- Check `SPACES_CDN_URL` is correctly formatted if using CDN

### Upload Issues

**"Invalid authorization token":**
- Verify `AUTH_TOKEN` in `.env` matches Igloo's "Auth Header" exactly
- Check for leading/trailing whitespace

**"File type not allowed":**
- Only `image/*`, `video/*`, and `audio/*` MIME types are accepted

### Container Issues

```bash
# Check container status
docker-compose ps

# View detailed logs
docker-compose logs --tail=100 igloo-uploads

# Rebuild from scratch
docker-compose down
docker-compose build --no-cache
docker-compose up -d
```

## Security Considerations

1. **Keep AUTH_TOKEN secret** - Anyone with this token can upload files to your Space
2. **Monitor your Space** - Set up DigitalOcean alerts for unusual usage
3. **Set Space policies** - Consider lifecycle rules to delete old files
4. **Use CDN** - The CDN adds a layer of caching and DDoS protection

## Protocol Reference

For details on the Igloo upload protocol, see:
- [Igloo Upload Endpoint Documentation](https://gist.0x8v.io/0x8v/781db4798c33410088e0fd8214d4bb4c)

## License

GLWT (Good Luck With That) Public License - see [LICENSE](LICENSE) file for details.
