import {defineConfig} from '@playwright/test'
export default defineConfig({testDir:'./tests',use:{baseURL:'http://127.0.0.1:4178',browserName:'chromium'},webServer:{command:'node tests/fixture.mjs',url:'http://127.0.0.1:4178',reuseExistingServer:false},workers:1})
