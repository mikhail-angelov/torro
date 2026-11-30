#!/bin/sh
bundle_resources=$(/usr/bin/dirname "$0")
exec "$bundle_resources/torro" --session
