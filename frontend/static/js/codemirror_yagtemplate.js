// CodeMirror, copyright (c) by Marijn Haverbeke and others
// Distributed under an MIT license: http://codemirror.net/LICENSE

(function(mod) {
  if (typeof exports == "object" && typeof module == "object") // CommonJS
    mod(require("../../lib/codemirror"));
  else if (typeof define == "function" && define.amd) // AMD
    define(["../../lib/codemirror"], mod);
  else // Plain browser env
    mod(CodeMirror);
})(function(CodeMirror) {
"use strict";

CodeMirror.defineMode("yagtemplate", function() {
  var keywords = {
    "block":true, "break":true, "catch":true, "continue":true, "define":true, "else":true, "end":true,
    "if":true,"range":true, "return":true, "template":true, "try":true, "while":true, "with":true
  };

  var atoms = {
    "true":true, "false":true, "nil":true,
    "print":true, "printf":true, "println":true,
    "and":true, "call":true, "html":true, "index":true, "js":true,
    "len":true, "not":true, "or":true,"urlquery":true, "eq":true, "ne":true,
    "lt":true, "le":true, "gt":true, "ge":true
  };

  var isOperatorChar = /[+\-*&^%:=<>!|\/]/;

  function tokenText(stream, state) {
    if (stream.match("{{")) {
      if (stream.match(/^-?\s*\/\*/)) {
        state.tokenize = tokenComment;
        return tokenComment(stream, state);
      }
      state.inTag = true;
      return null;
    }
    if (stream.match(/^\*\*[^*\n{]+?\*\*/)) return "strong";
    if (stream.match(/^\*[^*\s{][^*\n{]*?\*/) || stream.match(/^_[^_\s{][^_\n{]*?_/)) return "em";
    stream.next();
    stream.eatWhile(/[^{*_]/);
    return null;
  }

  function tokenTag(stream, state) {
    if (stream.match(/^-?\}\}/)) {
      state.inTag = false;
      return null;
    }
    var ch = stream.next();
    if (ch == '"' || ch == "'" || ch == "`") {
      state.tokenize = tokenString(ch);
      return state.tokenize(stream, state);
    }
    if (/[\d\.]/.test(ch)) {
      if (ch == ".") {
        if (!stream.match(/^[0-9]+([eE][\-+]?[0-9]+)?/)) {
          stream.eatWhile(/[\w\$_\xa1-￿]/);
          return "variable";
        }
      } else if (ch == "0") {
        stream.match(/^[xX][0-9a-fA-F]+/) || stream.match(/^0[0-7]+/);
      } else {
        stream.match(/^[0-9]*\.?[0-9]*([eE][\-+]?[0-9]+)?/);
      }
      return "number";
    }
    if (isOperatorChar.test(ch)) {
      stream.eatWhile(isOperatorChar);
      return null;
    }
    if (!/[\w\$_\xa1-￿]/.test(ch)) return null;
    stream.eatWhile(/[\w\$_\xa1-￿]/);
    var cur = stream.current();
    if (keywords.propertyIsEnumerable(cur)) return "keyword";
    if (atoms.propertyIsEnumerable(cur)) return "atom";
    if (typeof yagFuncs != "undefined" && yagFuncs.propertyIsEnumerable(cur)) return "variable-2";
    return "variable";
  }

  function tokenString(quote) {
    return function(stream, state) {
      var escaped = false, next, end = false;
      while ((next = stream.next()) != null) {
        if (next == quote && !escaped) {end = true; break;}
        escaped = !escaped && quote != "`" && next == "\\";
      }
      if (end || !(escaped || quote == "`"))
        state.tokenize = null;
      return "string";
    };
  }

  function tokenComment(stream, state) {
    var maybeEnd = false, ch;
    while ((ch = stream.next()) != null) {
      if (ch == "/" && maybeEnd) {
        stream.match(/^\s*-?\}\}/);
        state.tokenize = null;
        break;
      }
      maybeEnd = (ch == "*");
    }
    return "comment";
  }

  return {
    startState: function() {
      return {tokenize: null, inTag: false};
    },

    token: function(stream, state) {
      if (state.tokenize) return state.tokenize(stream, state);
      if (stream.eatSpace()) return null;
      return state.inTag ? tokenTag(stream, state) : tokenText(stream, state);
    },

    blockCommentStart: "{{/*",
    blockCommentEnd: "*/}}"
  };
});

CodeMirror.defineMIME("text/x-yagtemplate", "yagtemplate");

});
