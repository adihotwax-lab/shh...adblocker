#!/bin/sh
# Builds Shh-iPad.mobileconfig, the file the iPad installs, from profile.xml.
# The signature proves nothing: it comes from a throwaway certificate. It makes
# the file binary, because GitHub sends an unsigned one as plain text and Safari
# then shows the text instead of offering to install it.
set -e
cd "$(dirname "$0")"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
openssl req -x509 -newkey rsa:2048 -nodes -days 3650 -subj "/CN=Shh ad blocker" \
	-keyout "$tmp/key.pem" -out "$tmp/cert.pem" 2>/dev/null
openssl smime -sign -binary -nodetach -outform der -signer "$tmp/cert.pem" \
	-inkey "$tmp/key.pem" -in profile.xml -out Shh-iPad.mobileconfig
