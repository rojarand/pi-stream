module pi-signaling-server

go 1.26.1

require (
	github.com/golang-jwt/jwt/v5 v5.4.0
	github.com/gorilla/websocket v1.5.3
	pi-common v0.0.0
)

replace pi-common => ../pi-common
