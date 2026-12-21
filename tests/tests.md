# Service startup and shutdown tests

Run `go test -count=1 -v ./tests` from the project root. [main_test.go](main_test.go) opens temporary loopback sockets. It does not need a running service, database or broker.

## TestSlowRequests

| Case | Action | Expected result |
| --- | --- | --- |
| Occupied port | Start the API on an address already held by the test. | Startup returns an error. |
| Incomplete header | Send a GET request ending at `Host:` and leave the socket open. The header timeout is 100 ms. | The server closes the connection before the client's three-second deadline. |
| Incomplete body | Declare eight bytes in a POST and send just one. The read timeout is 200 ms. | The server closes the connection before the client's three-second deadline. |
| Shutdown after slow clients | Cancel the server after both requests. | The server exits without an error. |

## TestDrain

| Case | Action | Expected result |
| --- | --- | --- |
| Connection limit | Allow one connection, hold the first handler open and send a second request. | The second request cannot enter the handler during the 50 ms observation window. |
| Graceful shutdown | Cancel the server, wait for draining to start and release the first handler. | Shutdown completes without an error within three seconds. |
| Forced shutdown | Keep the first handler blocked beyond a 50 ms shutdown budget. | Shutdown returns a deadline error within three seconds. |

## TestDisconnect

Close the client socket after the handler starts waiting. The handler must receive `context.Canceled` within three seconds. Stopping the server afterward must succeed.

[All test guides](../README.md#verification)
