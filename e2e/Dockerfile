# The browser and Playwright have to fit, so this tag is the version of
# @playwright/test in package.json. scripts/test.sh compares the two.
FROM mcr.microsoft.com/playwright:v1.66.1-noble
WORKDIR /e2e
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY playwright.config.ts flow.spec.ts ./
USER pwuser
CMD ["node_modules/.bin/playwright", "test"]
