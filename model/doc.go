// Package model defines generation requests, responses and middleware.
//
// A [Model] generates a sequence of responses. A partial response is suitable
// for display. Only a completed response is ready to enter conversation
// history. A stream can fail after partial output, so check the error on every
// iteration.
//
// [NewExecutor] adapts a provider for middleware. Build one executor per
// configuration and keep credentials in the provider client. Use testutil for
// scripted responses in offline tests.
package model
