// Renders Discord components and markdown for dashboard previews, shared by the message creator and server previews.
(function () {
    "use strict";

    let BUTTON_STYLES = {
        1: { bg: "#5865f2", fg: "#fff" },
        2: { bg: "rgba(151, 151, 159, 0.12)", fg: "#dbdee1", border: "rgba(151, 151, 159, 0.2)" },
        3: { bg: "#248046", fg: "#fff" },
        4: { bg: "#da373c", fg: "#fff" },
        5: { bg: "rgba(151, 151, 159, 0.12)", fg: "#dbdee1", border: "rgba(151, 151, 159, 0.2)" }
    };

    function renderComponents(comps, parent) { comps.forEach(function (c) { parent.appendChild(renderComponent(c)); }); }

    function renderComponent(c) {
        switch (c.type) {
            case 10: return renderText(c.content || "", "mc-v2-text");
            case 17:
                let ct = div("mc-v2-container");
                ct.style.borderLeftColor = (typeof c.accent_color === "number") ? intToHex(c.accent_color) : "transparent";
                renderComponents(c.components || [], ct);
                return ct;
            case 9:
                let sec = div("mc-v2-section");
                let body = div("mc-v2-section-body");
                renderComponents(c.components || [], body);
                sec.appendChild(body);
                if (c.accessory) sec.appendChild(renderAccessory(c.accessory));
                return sec;
            case 1:
                let row = div("mc-v2-row");
                (c.components || []).forEach(function (ic) { row.appendChild(renderInteractive(ic)); });
                return row;
            case 14:
                let sep = div("mc-v2-separator");
                if (c.divider !== false) sep.classList.add("mc-divider");
                return sep;
            case 12:
                let g = div("mc-v2-gallery");
                (c.items || []).forEach(function (it) { if (it.media && it.media.url) g.appendChild(img(it.media.url, "mc-v2-gallery-item")); });
                return g;
            case 24: return renderCollapsible(c);
            default: return renderInteractive(c);
        }
    }

    // Like Discord, expanding an item is local to the viewer, so the preview toggles it on click. The
    // preview is rebuilt on every edit, so items the viewer toggled are remembered by label and position.
    let collapsibleToggled = {};

    function renderCollapsible(c) {
        let wrap = div("mc-v2-collapsible");
        (c.items || []).forEach(function (it, i) {
            let key = i + ":" + (it.label || "");
            let item = div("mc-v2-collapsible-item");
            let header = div("mc-v2-collapsible-header");
            let chevron = document.createElement("i");
            chevron.className = "fas fa-chevron-right mc-v2-collapsible-chevron";
            let text = div("mc-v2-collapsible-text");
            text.appendChild(div("mc-v2-collapsible-label", it.label || ""));
            if (it.description) text.appendChild(div("mc-v2-collapsible-desc", it.description));
            header.appendChild(chevron);
            header.appendChild(text);
            let body = div("mc-v2-collapsible-body");
            renderComponents(it.components || [], body);
            item.appendChild(header);
            item.appendChild(body);
            let open = key in collapsibleToggled ? collapsibleToggled[key] : !!it.expanded;
            if (open) item.classList.add("mc-open");
            header.addEventListener("click", function () { collapsibleToggled[key] = item.classList.toggle("mc-open"); });
            wrap.appendChild(item);
        });
        return wrap;
    }

    function renderOverflowMenu(c) {
        let wrap = div("mc-v2-overflow");
        let trigger = div("mc-v2-button mc-v2-overflow-trigger");
        let dots = document.createElement("i");
        dots.className = "fas fa-ellipsis-h";
        trigger.appendChild(dots);
        let st = BUTTON_STYLES[2];
        trigger.style.backgroundColor = st.bg; trigger.style.color = st.fg; trigger.style.borderColor = st.border;

        let menu = div("mc-v2-overflow-menu");
        (c.groups || []).forEach(function (g, gi) {
            if (gi > 0) menu.appendChild(div("mc-v2-overflow-divider"));
            if (g.label) menu.appendChild(div("mc-v2-overflow-group", g.label));
            (g.components || []).forEach(function (it) {
                let row = div("mc-v2-overflow-item" + (it.style === 2 ? " mc-danger" : ""));
                if (it.emoji && (it.emoji.id || it.emoji.name)) row.appendChild(emojiNode(it.emoji));
                let text = div("mc-v2-overflow-text");
                text.appendChild(div("", it.label || "Action"));
                if (it.description) text.appendChild(div("mc-v2-overflow-desc", it.description));
                row.appendChild(text);
                if (it.style === 3) row.appendChild(linkArrow());
                menu.appendChild(row);
            });
        });

        trigger.addEventListener("click", function (e) {
            e.stopPropagation();
            let wasOpen = wrap.classList.contains("mc-open");
            closeOverflowMenus();
            if (wasOpen) return;
            wrap.classList.add("mc-open");
            placeOverflowMenu(trigger, menu);
        });
        wrap.appendChild(trigger);
        wrap.appendChild(menu);
        return wrap;
    }

    function linkArrow() {
        let ns = "http://www.w3.org/2000/svg";
        let svg = document.createElementNS(ns, "svg");
        svg.setAttribute("viewBox", "0 0 24 24");
        svg.setAttribute("class", "mc-v2-overflow-arrow");
        let path = document.createElementNS(ns, "path");
        path.setAttribute("d", "M7 17 17 7M8 7h9v9");
        path.setAttribute("fill", "none");
        path.setAttribute("stroke", "currentColor");
        path.setAttribute("stroke-width", "2");
        path.setAttribute("stroke-linecap", "round");
        path.setAttribute("stroke-linejoin", "round");
        svg.appendChild(path);
        return svg;
    }

    // The menu is fixed to the viewport so the preview's scroll area can't clip it. It opens below and
    // to the right of its button, flipping up or left when that would run off screen.
    function placeOverflowMenu(trigger, menu) {
        let margin = 8;
        let anchor = trigger.getBoundingClientRect();
        let size = menu.getBoundingClientRect();

        let left = anchor.left;
        if (left + size.width > window.innerWidth - margin) left = anchor.right - size.width;
        let top = anchor.bottom + 4;
        if (top + size.height > window.innerHeight - margin) top = anchor.top - size.height - 4;

        menu.style.left = Math.max(margin, left) + "px";
        menu.style.top = Math.max(margin, top) + "px";
    }

    function closeOverflowMenus() {
        document.querySelectorAll(".mc-v2-overflow.mc-open").forEach(function (m) { m.classList.remove("mc-open"); });
    }

    // Dashboard pages load this script again on every navigation, so the listeners are only added once.
    if (!window.YAGOverflowMenuListeners) {
        window.YAGOverflowMenuListeners = true;
        document.addEventListener("click", closeOverflowMenus);
        window.addEventListener("scroll", closeOverflowMenus, true);
        window.addEventListener("resize", closeOverflowMenus);
    }

    let THUMBNAIL_SIZE_CLASSES = { 1: "mc-v2-thumb-large", 2: "mc-v2-thumb-medium", 3: "mc-v2-thumb-medium", 4: "mc-v2-thumb-small" };

    function renderAccessory(acc) {
        if (acc.type === 11 && acc.media) return img(acc.media.url, "mc-v2-thumb " + (THUMBNAIL_SIZE_CLASSES[acc.size] || "mc-v2-thumb-large"));
        if (acc.type === 2 || acc.type === 25) return renderInteractive(acc);
        return div("");
    }

    function renderInteractive(c) {
        switch (c.type) {
            case 2:
                let st = BUTTON_STYLES[c.style] || BUTTON_STYLES[2];
                let b = div("mc-v2-button");
                if (c.emoji && (c.emoji.id || c.emoji.name)) b.appendChild(emojiNode(c.emoji));
                b.appendChild(span(c.label || (c.style === 5 ? "Link" : "Button")));
                b.style.backgroundColor = st.bg; b.style.color = st.fg;
                if (st.border) b.style.borderColor = st.border;
                if (c.style === 5) { // link buttons show an external-link indicator, like Discord
                    let icon = document.createElement("i");
                    icon.className = "fas fa-external-link-alt mc-v2-link-icon";
                    b.appendChild(icon);
                }
                return b;
            case 3: case 5: case 6: case 7: case 8:
                return div("mc-v2-select", c.placeholder || "Select…");
            case 25:
                return renderOverflowMenu(c);
            default:
                return div("mc-v2-unknown", "[component type " + c.type + "]");
        }
    }

    function renderText(text, cls) { let d = div(cls || ""); d.appendChild(renderMarkdown(text)); return d; }

    function intToHex(i) { let s = (i & 0xffffff).toString(16); while (s.length < 6) s = "0" + s; return "#" + s; }

    function div(cls, text) { let d = document.createElement("div"); if (cls) d.className = cls; if (text != null) d.textContent = text; return d; }
    function span(text) { let s = document.createElement("span"); s.textContent = text; return s; }
    function img(url, cls) {
        let i = document.createElement("img");
        i.src = url; if (cls) i.className = cls;
        i.onerror = function () { i.style.display = "none"; };
        return i;
    }

    function emojiNode(emoji) {
        if (window.YAGEmojiPicker) return YAGEmojiPicker.render(emoji, "mc-emoji");
        return span(emoji.name || "");
    }

    // ---- Markdown renderer ----
    // Inline patterns follow simple-markdown, the parser Discord's client is built on.
    let INLINE_RULES = [
        { regex: /\\([^0-9A-Za-z\s])/, build: function (match) { return document.createTextNode(match[1]); } },
        { regex: /(`+)([\s\S]*?[^`])\1(?!`)/, build: buildInlineCodeNode },
        { regex: /\|\|([\s\S]+?)\|\|/, tag: "span", className: "mc-md-spoiler" },
        { regex: /\*\*((?:\\[\s\S]|[^\\])+?)\*\*(?!\*)/, tag: "strong" },
        { regex: /__((?:\\[\s\S]|[^\\])+?)__(?!_)/, tag: "u" },
        { regex: /\*(?=\S)((?:\*\*|\\[\s\S]|\s+(?:\\[\s\S]|[^\s*\\]|\*\*)|[^\s*\\])+?)\*(?!\*)/, tag: "em" },
        { regex: /\b_((?:__|\\[\s\S]|[^\\_])+?)_\b/, tag: "em" },
        { regex: /~~([\s\S]+?)~~/, tag: "s" },
        { regex: /\[((?:\[[^\]]*\]|[^\[\]]|\](?=[^\[]*\]))*)\]\(\s*<?((?:\([^)]*\)|[^\s\\]|\\.)*?)>?\s*\)/, build: buildLinkNode },
        { regex: /<(https?:\/\/[^ >]+)>/, build: buildUrlNode },
        { regex: /https?:\/\/[^\s<]+[^<.,:;"')\]\s]/, build: buildUrlNode },
        { regex: /<(a?):(\w{2,32}):(\d{15,22})>/, build: buildCustomEmojiNode },
        { regex: /<t:(-?\d{1,17})(?::([tTdDfFR]))?>/, build: buildTimestampNode }
    ];

    let TIMESTAMP_FORMATS = {
        t: { timeStyle: "short" },
        T: { timeStyle: "medium" },
        d: { year: "numeric", month: "2-digit", day: "2-digit" },
        D: { dateStyle: "long" },
        f: { dateStyle: "long", timeStyle: "short" },
        F: { dateStyle: "full", timeStyle: "short" }
    };

    let RELATIVE_UNITS = [
        ["year", 31536000], ["month", 2592000], ["day", 86400], ["hour", 3600], ["minute", 60], ["second", 1]
    ];

    function formatRelativeTime(date) {
        let diff = (date.getTime() - Date.now()) / 1000;
        let unit = RELATIVE_UNITS.find(function (u) { return Math.abs(diff) >= u[1]; }) || RELATIVE_UNITS[RELATIVE_UNITS.length - 1];
        let numeric = unit[0] === "second" ? "auto" : "always";
        return new Intl.RelativeTimeFormat(undefined, { numeric: numeric }).format(Math.round(diff / unit[1]), unit[0]);
    }

    function buildTimestampNode(match) {
        let date = new Date(Number(match[1]) * 1000);
        if (isNaN(date.getTime())) return document.createTextNode(match[0]);
        let style = match[2] || "f";
        let node = document.createElement("span");
        node.className = "mc-md-timestamp";
        node.textContent = style === "R" ? formatRelativeTime(date) : date.toLocaleString(undefined, TIMESTAMP_FORMATS[style]);
        node.title = date.toLocaleString(undefined, TIMESTAMP_FORMATS.F);
        return node;
    }

    function buildCustomEmojiNode(match) {
        return emojiNode({ id: match[3], name: match[2], animated: match[1] === "a" });
    }

    function buildInlineCodeNode(match) {
        let code = document.createElement("code");
        code.className = "mc-md-code";
        code.textContent = match[2].replace(/^ (?= *`)|(` *) $/g, "$1");
        return code;
    }

    function anchorNode(href) {
        let anchor = document.createElement("a");
        anchor.href = href;
        anchor.target = "_blank";
        anchor.rel = "noopener noreferrer";
        return anchor;
    }

    function buildLinkNode(match) {
        if (!/^https?:\/\//i.test(match[2])) return document.createTextNode(match[0]);
        let anchor = anchorNode(match[2]);
        appendInlineMarkdown(anchor, match[1]);
        return anchor;
    }

    function buildUrlNode(match) {
        let url = match[1] || match[0];
        let anchor = anchorNode(url);
        anchor.textContent = url;
        return anchor;
    }

    function buildInlineNode(rule, match) {
        if (rule.build) return rule.build(match);
        let node = document.createElement(rule.tag);
        if (rule.className) node.className = rule.className;
        appendInlineMarkdown(node, match[1]);
        return node;
    }

    function appendText(parent, text) {
        text.split("\n").forEach(function (line, i) {
            if (i > 0) parent.appendChild(document.createElement("br"));
            if (line) parent.appendChild(document.createTextNode(line));
        });
    }

    // Parses inline markdown in `text`, appending the resulting nodes to `parent`.
    function appendInlineMarkdown(parent, text) {
        while (text.length) {
            let earliest = null;
            for (let i = 0; i < INLINE_RULES.length; i++) {
                let match = INLINE_RULES[i].regex.exec(text);
                if (match && (!earliest || match.index < earliest.match.index)) {
                    earliest = { rule: INLINE_RULES[i], match: match };
                }
            }
            if (!earliest) { appendText(parent, text); return; }
            if (earliest.match.index > 0) appendText(parent, text.slice(0, earliest.match.index));
            parent.appendChild(buildInlineNode(earliest.rule, earliest.match));
            text = text.slice(earliest.match.index + earliest.match[0].length);
        }
    }

    // Inline-only markdown (no headings / lists / code blocks), e.g. for embed field names.
    function renderInlineMarkdown(text) {
        let fragment = document.createDocumentFragment();
        appendInlineMarkdown(fragment, String(text));
        return fragment;
    }

    let BLOCK_PATTERNS = {
        listItem: /^(\s*)([-*]|\d+\.)\s+(.*)$/,
        heading: /^(#{1,3})\s+(.*)$/,
        subtext: /^-#\s+(.*)$/,
        quote: /^ *>(?!>>) (.*)$/,
        quoteRest: /^ *>>> (.*)$/
    };

    function isQuoteLine(line) { return BLOCK_PATTERNS.quote.test(line) || BLOCK_PATTERNS.quoteRest.test(line); }

    function isBlockLine(line, inQuote) {
        return BLOCK_PATTERNS.listItem.test(line) ||
            BLOCK_PATTERNS.heading.test(line) || BLOCK_PATTERNS.subtext.test(line) || (!inQuote && isQuoteLine(line));
    }

    // Full Discord markdown (code blocks, headings, subtext, quotes, lists, inline marks), e.g. for
    // message content, Text Display components, embed descriptions and field values.
    function renderMarkdown(text) {
        let fragment = document.createDocumentFragment();
        // Split on fenced code blocks; odd indices hold the (literal) code body.
        let segments = String(text).split(/```(?:[a-zA-Z0-9_+\-]*\n)?([\s\S]*?)```/);
        segments.forEach(function (segment, index) {
            if (index % 2 === 1) fragment.appendChild(buildCodeBlockNode(segment.replace(/\n$/, "")));
            else {
                if (index > 0) segment = segment.replace(/^\n/, "");
                if (index < segments.length - 1) segment = segment.replace(/\n$/, "");
                if (segment) appendMarkdownBlocks(fragment, segment);
            }
        });
        return fragment;
    }

    function buildCodeBlockNode(code) {
        let pre = document.createElement("pre");
        pre.className = "mc-md-codeblock";
        let codeEl = document.createElement("code");
        codeEl.textContent = code;
        pre.appendChild(codeEl);
        return pre;
    }

    function buildBlockNode(className, text) {
        let node = document.createElement("div");
        node.className = className;
        appendInlineMarkdown(node, text);
        return node;
    }

    function buildQuoteNode(text) {
        let blockquote = document.createElement("blockquote");
        blockquote.className = "mc-md-quote";
        appendMarkdownBlocks(blockquote, text, true);
        return blockquote;
    }

    function appendMarkdownBlocks(parent, text, inQuote) {
        let lines = text.split("\n");
        let i = 0;
        while (i < lines.length) {
            let line = lines[i];
            if (BLOCK_PATTERNS.listItem.test(line)) {
                i = appendListBlock(parent, lines, i);
                continue;
            }
            let heading = BLOCK_PATTERNS.heading.exec(line);
            if (heading) { parent.appendChild(buildBlockNode("mc-md-h mc-md-h" + heading[1].length, heading[2])); i++; continue; }
            let subtext = BLOCK_PATTERNS.subtext.exec(line);
            if (subtext) { parent.appendChild(buildBlockNode("mc-md-subtext", subtext[1])); i++; continue; }
            if (!inQuote) {
                let quoteRest = BLOCK_PATTERNS.quoteRest.exec(line);
                if (quoteRest) {
                    parent.appendChild(buildQuoteNode([quoteRest[1]].concat(lines.slice(i + 1)).join("\n")));
                    return;
                }
                if (BLOCK_PATTERNS.quote.test(line)) {
                    let quoted = [], match;
                    for (; i < lines.length && (match = BLOCK_PATTERNS.quote.exec(lines[i])); i++) quoted.push(match[1]);
                    parent.appendChild(buildQuoteNode(quoted.join("\n")));
                    continue;
                }
            }
            i = appendParagraphBlock(parent, lines, i, inQuote);
        }
    }

    function parseListItem(line) {
        let match = BLOCK_PATTERNS.listItem.exec(line);
        if (!match) return null;
        let ordered = match[2] !== "-" && match[2] !== "*";
        return { indent: match[1].length, ordered: ordered, number: ordered ? parseInt(match[2], 10) : 0, text: match[3] };
    }

    // Appends consecutive list items of one kind, nesting more-indented items under the item above
    // them; returns the index of the next unconsumed line.
    function appendListBlock(parent, lines, start) {
        let first = parseListItem(lines[start]);
        let listEl = document.createElement(first.ordered ? "ol" : "ul");
        listEl.className = "mc-md-list";
        if (first.ordered) listEl.start = first.number;
        let i = start, item = null, current;
        while (i < lines.length && (current = parseListItem(lines[i]))) {
            if (item && current.indent > first.indent) { i = appendListBlock(item, lines, i); continue; }
            if (current.indent < first.indent || current.ordered !== first.ordered) break;
            item = document.createElement("li");
            appendInlineMarkdown(item, current.text);
            listEl.appendChild(item);
            i++;
        }
        parent.appendChild(listEl);
        return i;
    }

    // Appends a run of consecutive non-block lines as one paragraph, parsed together so inline marks
    // can span line breaks; returns the index of the next unconsumed line.
    function appendParagraphBlock(parent, lines, start, inQuote) {
        let paragraph = document.createElement("div");
        paragraph.className = "mc-md-line";
        let i = start;
        while (i < lines.length && (i === start || !isBlockLine(lines[i], inQuote))) i++;
        appendInlineMarkdown(paragraph, lines.slice(start, i).join("\n"));
        parent.appendChild(paragraph);
        return i;
    }

    window.YAGDiscordPreview = {
        renderComponents: renderComponents,
        renderComponent: renderComponent,
        renderText: renderText,
        renderMarkdown: renderMarkdown,
        renderInlineMarkdown: renderInlineMarkdown,
        emojiNode: emojiNode
    };
})();
