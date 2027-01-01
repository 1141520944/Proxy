# Proxy
This is an intranet penetration tool implemented in Go based on TCP socket programming. It is similar to Nginx but is a remote reverse proxy rather than a local port reverse proxy.

# 1.0.0

### Features:

Implemented intranet penetration functionality. The features are integrated into Gin routes, allowing the client to create and close interfaces with a single click.

### Description:

> ## proxy-server: /api/server/router.go:

```go
	server.POST("/init", serverHandler.ServerInit)// Establish client listening port and display port
	server.POST("/check", serverHandler.ServerCheckIsExist)// Check if the port is occupied
	server.GET("/check/show_port/:show_port", serverHandler.ServerCheckByShowPort)// Check if the intranet penetration service exists
	server.GET("/select/show_port/:show_port", serverHandler.Server_SelectByShowPort)// Get detailed information of the corresponding service
```

> ## proxt-client: /api/client/router.go

```go
	client.POST("/server/init", clientHandler.ServerCheckAndInit)// Client - one-click detection and creation of server listening service
	client.GET("/server/connect/:show_port", clientHandler.ClientConnectServer)// Client - one-click connection to server
	client.GET("/server/disconnect/:show_port", clientHandler.ClientDisConnect)// Client - one-click closure of intranet penetration service
```

### Environment:

go+mysql

Table: The `server` table is automatically created under the `proxy` database.

### Running:

```go
// Run inside the corresponding folders
go mod tidy
```

```go
// Modify server configuration file
// Modify client configuration file
// Modify default fields in client file: /api/client/S_check_init.go (Modify ip and port, otherwise it can only be set locally; this will be moved to the configuration file later)
```

### Issues:

> ### Client request to /server/init takes too long—around 10s.

> ### If the client does not request the server, logic errors may occur. For example, if no server record is created in the database, attempting to establish a listener may lead to a socket listening dead loop.
>
> #### Although a maximum duration of 3 hours is set for each listener, bugs may still exist. I didn't solve this on the backend; I wanted to handle it on the client side using multiple net.http requests to the server for continuous parsing to avoid it, which ultimately made it very complex. I wrote it too clumsily.

> ## Logic is quite messy

> #### Server: How to implement the use of many channels for mutual calls when establishing the intranet penetration service; I feel my implementation has issues.

> #### Client: How to implement establishing and disconnecting client connections. The request ended but the listening goroutine did not close; this was a bug I encountered while writing. On the backend, it kept showing the port was occupied, preventing new listeners. I utilized this on the client side by sending a signal in another request to close the listener. I feel my approach is problematic—am I coding using bugs? I don't know, I'm only a junior in college.

> #### Other issues have not been discovered yet, and naming may not be standard. I wrote the logic for one request per file, and many tests are written directly into the logic, which may make it difficult to read.

### Next Version Plans:

> ## Use gRPC to replace net.http requests to the server.
>
> ### Add a UI for the client to analyze and speed up that 10s request.
>
> ### Fix previous issues and refactor the code.

# 1.0.1

## Changes

1. Standardized file formatting and used interfaces in many places. Although I'm not entirely sure why to do it that way (I know Java), I followed how the experts do it.
2. Added user login and implemented client interfaces.

	## Solutions

> ## Solved the 10s request issue from the previous version, reducing it to 1s. I think my previous implementation was poor; after moving it into a goroutine and adding more listeners, it became faster. I don't fully understand it either; Go is just awesome that even a novice like me can optimize it.

> ### Thinking about it later, the client approach should be correct. I saw a post describing it this way: first make a request to get a code, use that code to make another request (execute business logic), and then use a timer to poll for the result. I realized it's basically the same. This method is similar to WeChat Mini Program's openid. My client follows a similar logic; I previously thought I wrote it poorly.

## Issues

> ### No UI interface; operation is still too clumsy.
>
> ## Original issues aren't fully solved, and new issues keep popping up—continuously iterating.

# 1.0.2

## Additions

> ## Thanks to the open-source experts, I now have a UI. Address: https://wails.io/zh-Hans/docs/gettingstarted/firstproject The experts are awesome!! I will implement it slowly and make it usable!!

## Recently, I've had some interviews. Wish me luck!!

> ### Demo video available at: https://www.bilibili.com/video/BV1Yo4y1A7SP/?spm_id_from=333.999.0.0&vd_source=893db7ccf39aa64845186194a3ab6f1a
