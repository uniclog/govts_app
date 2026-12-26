go run ./cmd/voice-load -server 193.187.92.89:9000 -channel 1 -sessions 20 -speakers 6 -duration 2m

npm run build-all

npm run deploy-all

go run github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0 build


ssh -L 9100:127.0.0.1:19100 user@server
