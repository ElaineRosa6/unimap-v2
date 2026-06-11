// HTML Sanitizer - strips dangerous elements and attributes
// Prevents XSS when using innerHTML
var HTMLSanitizer = (function() {
	var allowedTags = new Set([
		'a', 'abbr', 'b', 'blockquote', 'br', 'code', 'dd', 'del', 'div',
		'dl', 'dt', 'em', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'hr', 'i',
		'img', 'ins', 'li', 'ol', 'p', 'pre', 'q', 's', 'small', 'span',
		'strong', 'sub', 'sup', 'table', 'tbody', 'td', 'tfoot', 'th',
		'thead', 'tr', 'u', 'ul'
	]);
	var allowedAttrs = new Set([
		'href', 'src', 'alt', 'title', 'class', 'id', 'style',
		'colspan', 'rowspan', 'width', 'height', 'target', 'rel',
		'placeholder', 'value', 'type', 'name', 'checked', 'disabled',
		'data-engine', 'data-id', 'data-name'
	]);
	var eventAttrPattern = /^on/i;
	var dangerousProtocols = /^\s*(javascript|data|vbscript)\s*:/i;

	function sanitize(html) {
		if (!html || typeof html !== 'string') return '';
		var div = document.createElement('div');
		div.innerHTML = html;
		sanitizeNode(div);
		return div.innerHTML;
	}

	function sanitizeNode(node) {
		var children = Array.prototype.slice.call(node.childNodes);
		for (var i = 0; i < children.length; i++) {
			var child = children[i];
			if (child.nodeType === 1) {
				var tag = child.tagName.toLowerCase();
				if (!allowedTags.has(tag)) {
					var text = document.createTextNode(child.textContent);
					node.replaceChild(text, child);
					continue;
				}
				var attrs = Array.prototype.slice.call(child.attributes);
				for (var j = 0; j < attrs.length; j++) {
					var attr = attrs[j];
					if (eventAttrPattern.test(attr.name)) {
						child.removeAttribute(attr.name);
					} else if (!allowedAttrs.has(attr.name.toLowerCase())) {
						child.removeAttribute(attr.name);
					} else if (attr.value && dangerousProtocols.test(attr.value)) {
						child.removeAttribute(attr.name);
					}
				}
				sanitizeNode(child);
			}
		}
	}

	function safeSetHTML(element, html) {
		if (!element) return;
		element.innerHTML = sanitize(html);
	}

	return { sanitize: sanitize, safeSetHTML: safeSetHTML };
})();
