# Browser runner for `make browser-check`: Playwright's Linux image, where
# Chromium and WebKit both take real pointer input (Playwright's macOS WebKit
# does not). Playwright stays a verification tool, not an app dependency.
ARG PLAYWRIGHT_VERSION=1.65.1
FROM mcr.microsoft.com/playwright:v${PLAYWRIGHT_VERSION}-noble
ARG PLAYWRIGHT_VERSION
WORKDIR /opt/browser-check
RUN npm init -y >/dev/null && npm install --no-audit --no-fund "playwright@${PLAYWRIGHT_VERSION}" >/dev/null
COPY forward.js ./
# The suites expect full Chrome for Testing (CHROMIUM_EXECUTABLE), as on hosts,
# not Playwright's default headless shell. The path differs by architecture.
# They were written against overlay scrollbars (macOS, phones), which take no
# layout width; Linux Chrome's classic 15px bars would narrow every layout.
RUN printf '#!/bin/sh\nexec %s --hide-scrollbars "$@"\n' \
      "$(ls -d /ms-playwright/chromium-*/chrome-linux*/chrome | head -1)" > /opt/browser-check/chrome \
 && chmod +x /opt/browser-check/chrome
ENV PLAYWRIGHT_MODULE=/opt/browser-check/node_modules/playwright
