// Package router provides a declarative, multi-screen client-side router for
// Matrix terminal applications.
//
// It supports hierarchical nested routes with [Outlet], static and parameterized
// path matching (`:id`, optional `:section?`, and catch-all `*filepath`),
// specificity-based ranking, route enter and leave guards, persistent [History]
// navigation stacks with JSON deep-link snapshots, per-entry focus restoration,
// [Route.KeepAlive] state preservation via [matrix.Activity], and ready-to-use
// navigation primitives ([Link], [Breadcrumbs], [TabRouter]).
package router
