// Package javaadapter is the adapter of the server for Java Edition clients.
// It exposes a multi-version server.Listener covering Java Edition 26.1 through
// 26.3 (protocols 775–777), translating world chunks, entities, inventories,
// commands, chat, and gameplay actions to the neutral server contracts.
//
// It is named javaadapter, not java, so that it reads apart from net/java,
// the protocol library it is built on.
package javaadapter
