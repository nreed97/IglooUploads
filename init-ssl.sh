#!/bin/bash
# =============================================================================
# IglooUploads SSL Initialization Script
# =============================================================================
# This script handles the initial SSL certificate setup using Let's Encrypt.
# Run this ONCE before starting the main application.
#
# Usage: ./init-ssl.sh
# =============================================================================

set -e

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

echo -e "${GREEN}========================================${NC}"
echo -e "${GREEN}IglooUploads SSL Initialization${NC}"
echo -e "${GREEN}========================================${NC}"

# Check if .env file exists
if [ ! -f .env ]; then
    echo -e "${RED}Error: .env file not found!${NC}"
    echo "Please copy .env.example to .env and configure it first:"
    echo "  cp .env.example .env"
    echo "  nano .env"
    exit 1
fi

# Load environment variables
source .env

# Validate required variables
if [ -z "$DOMAIN" ]; then
    echo -e "${RED}Error: DOMAIN not set in .env${NC}"
    exit 1
fi

if [ -z "$CERTBOT_EMAIL" ]; then
    echo -e "${RED}Error: CERTBOT_EMAIL not set in .env${NC}"
    exit 1
fi

echo -e "${YELLOW}Domain: ${DOMAIN}${NC}"
echo -e "${YELLOW}Email: ${CERTBOT_EMAIL}${NC}"
echo ""

# Create required volumes
echo "Creating Docker volumes..."
docker volume create igloo-certbot-certs
docker volume create igloo-certbot-webroot

# Start a temporary server to handle ACME challenges
echo ""
echo -e "${YELLOW}Starting temporary server for ACME challenge...${NC}"
echo "This will listen on port 80 to complete the domain verification."
echo ""

# Run a simple nginx container to serve ACME challenges
docker run -d --rm \
    --name igloo-acme-server \
    -p 80:80 \
    -v igloo-certbot-webroot:/var/www/certbot \
    nginx:alpine \
    sh -c "mkdir -p /var/www/certbot/.well-known/acme-challenge && nginx -g 'daemon off;' -c /dev/stdin" <<'NGINX_CONF'
events { worker_connections 1024; }
http {
    server {
        listen 80;
        server_name _;
        location /.well-known/acme-challenge/ {
            root /var/www/certbot;
        }
        location / {
            return 200 'ACME server ready';
            add_header Content-Type text/plain;
        }
    }
}
NGINX_CONF

# Wait for server to start
sleep 2

# Check if server is running
if ! docker ps | grep -q igloo-acme-server; then
    echo -e "${RED}Error: Failed to start temporary ACME server${NC}"
    exit 1
fi

echo -e "${GREEN}Temporary server started successfully${NC}"
echo ""

# Request certificate
echo -e "${YELLOW}Requesting SSL certificate from Let's Encrypt...${NC}"
echo ""

docker run --rm \
    -v igloo-certbot-certs:/etc/letsencrypt \
    -v igloo-certbot-webroot:/var/www/certbot \
    certbot/certbot certonly \
    --webroot \
    -w /var/www/certbot \
    --email "$CERTBOT_EMAIL" \
    --domain "$DOMAIN" \
    --agree-tos \
    --no-eff-email \
    --non-interactive \
    --force-renewal

CERTBOT_EXIT=$?

# Stop temporary server
echo ""
echo "Stopping temporary ACME server..."
docker stop igloo-acme-server 2>/dev/null || true

if [ $CERTBOT_EXIT -eq 0 ]; then
    echo ""
    echo -e "${GREEN}========================================${NC}"
    echo -e "${GREEN}SSL certificate obtained successfully!${NC}"
    echo -e "${GREEN}========================================${NC}"
    echo ""
    echo "You can now start the application:"
    echo "  docker-compose up -d"
    echo ""
    echo "Certificate details:"
    docker run --rm \
        -v igloo-certbot-certs:/etc/letsencrypt:ro \
        certbot/certbot certificates
else
    echo ""
    echo -e "${RED}========================================${NC}"
    echo -e "${RED}Failed to obtain SSL certificate${NC}"
    echo -e "${RED}========================================${NC}"
    echo ""
    echo "Common issues:"
    echo "  - Domain DNS not pointing to this server"
    echo "  - Port 80 blocked by firewall"
    echo "  - Rate limit exceeded (try again later)"
    echo ""
    echo "To debug, check that your domain resolves to this server:"
    echo "  dig $DOMAIN"
    echo "  curl http://$DOMAIN/.well-known/acme-challenge/test"
    exit 1
fi
