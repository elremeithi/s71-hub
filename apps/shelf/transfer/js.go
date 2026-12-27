package transfer

import _ "embed"

// JS is transfer.js, for the servers' pages.
//
//go:embed transfer.js
var JS []byte
