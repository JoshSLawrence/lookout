package search

// CloseMatchUnpinned is CloseMatch's SQL without the pin, for the test that
// shows the pin changes which rows are close.
var CloseMatchUnpinned = Query.closeMatch
