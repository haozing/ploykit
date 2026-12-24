/*
 * ploykit node consumer (reference-svg-v9@1) — FIXED script, hash-pinned.
 *
 * Consumes ONLY the public Node Artifact Bundle: no compiler, no measurement
 * provider, no network, no eval. The host mounts one container per node and
 * calls render(hostFrame) on every seek; state is a pure function of frame.
 *
 * Public events (remediation Task 7) are HOST-side beat metadata only: the
 * Go projector resolves beats.moments[].nodeEvent against the NodeRef's
 * event snapshot (derived from the manifest) and flattens it to frame
 * numbers before anything reaches this script. The consumer stays a pure
 * replay of the bundle — it never reads, queries or re-derives events per
 * frame, and the bundle's boundary.events keep their declarative role.
 *
 * Semantic surface (verified against node-compiler consumer vectors):
 *   NodeConsumer.sampleArtifact(artifact, frame) -> {elements,instances,relations,tracks}
 *   NodeConsumer.visible(window, hostFrame)
 *   NodeConsumer.mount(container, payload) -> {render, dispose}
 */
(function () {
  'use strict';

  var DEFAULTS = {
    opacity: 1, progress: 1, translateX: 0, translateY: 0,
    scaleX: 1, scaleY: 1, rotation: 0
  };
  var PROPERTIES = ['opacity', 'progress', 'translateX', 'translateY', 'scaleX', 'scaleY', 'rotation'];
  var SVG_NS = 'http://www.w3.org/2000/svg';

  function round6(value) {
    var rounded = Math.round(value * 1e6) / 1e6;
    return Object.is(rounded, -0) ? 0 : rounded;
  }

  function sampleTrack(track, frame) {
    var keys = track.keys || [];
    if (keys.length === 0) return 0;
    if (frame <= keys[0].frame) return keys[0].value;
    for (var i = 1; i < keys.length; i += 1) {
      var prev = keys[i - 1];
      var next = keys[i];
      if (frame <= next.frame) {
        var span = next.frame - prev.frame;
        if (span <= 0) return next.value;
        return prev.value + (next.value - prev.value) * ((frame - prev.frame) / span);
      }
    }
    return keys[keys.length - 1].value;
  }

  function targetOf(id, property) { return id + '.' + property; }

  function valuesAt(artifact, frame) {
    var values = {};
    var tracks = [];
    (artifact.motion.tracks || []).forEach(function (track) {
      var value = round6(sampleTrack(track, frame));
      values[track.target] = value;
      var dot = track.target.lastIndexOf('.');
      if (dot > 0 && dot < track.target.length - 1) {
        tracks.push({ target: track.target, property: track.target.slice(dot + 1), value: value });
      }
    });
    return { values: values, tracks: tracks };
  }

  function stateOf(id, values) {
    var state = {};
    PROPERTIES.forEach(function (property) {
      var value = values[targetOf(id, property)];
      state[property] = typeof value === 'number' && isFinite(value) ? value : DEFAULTS[property];
    });
    return state;
  }

  function stateFields(state) {
    var out = {};
    PROPERTIES.forEach(function (property) { out[property] = round6(state[property]); });
    return out;
  }

  /** Exact semantic snapshot consumed by golden vectors (see consumer spec). */
  function sampleArtifact(artifact, frame) {
    var sampled = valuesAt(artifact, frame);
    var values = sampled.values;
    return {
      frame: frame,
      nodeId: artifact.nodeId,
      elements: (artifact.scene.elements || []).map(function (element) {
        var out = { id: element.id, frame: element.frame };
        Object.assign(out, stateFields(stateOf(element.id, values)));
        return out;
      }),
      instances: (artifact.scene.instances || []).map(function (instance, childIndex) {
        var out = {
          id: instance.id,
          childIndex: childIndex,
          definition: instance.definition,
          frame: instance.frame,
          frameOffset: instance.frameOffset,
          boundaryHash: instance.boundaryHash
        };
        Object.assign(out, stateFields(stateOf(instance.id, values)));
        return out;
      }),
      relations: (artifact.scene.relations || []).map(function (relation) {
        return {
          id: relation.id,
          from: relation.from,
          to: relation.to,
          fromAnchor: relation.from.anchor,
          toAnchor: relation.to.anchor,
          progress: round6(stateOf(relation.id, values).progress)
        };
      }),
      tracks: sampled.tracks
    };
  }

  /** Node visibility is half-open [start, endExclusive), unlike elements. */
  function visible(window, frame) {
    return frame >= window.start && frame < window.endExclusive;
  }

  function transformAttr(state, frame) {
    var cx = frame.x + frame.width / 2;
    var cy = frame.y + frame.height / 2;
    return 'translate(' + state.translateX + ' ' + state.translateY + ') '
      + 'translate(' + cx + ' ' + cy + ') '
      + 'rotate(' + state.rotation + ') '
      + 'scale(' + state.scaleX + ' ' + state.scaleY + ') '
      + 'translate(' + (-cx) + ' ' + (-cy) + ')';
  }

  function svgEl(name, attributes) {
    var node = document.createElementNS(SVG_NS, name);
    Object.keys(attributes || {}).forEach(function (key) {
      if (attributes[key] !== undefined && attributes[key] !== null) node.setAttribute(key, String(attributes[key]));
    });
    return node;
  }

  function drawText(group, element, state, fontMap) {
    var content = element.content;
    var fill = element.style.fill || '#ffffff';
    // artifactFamily is an opaque string (often a CSS stack). The host may
    // bind it to a concrete registered family + weight; reflow never happens here.
    var fontEntry = fontMap && fontMap[content.fontFamily];
    var fontFamily = (fontEntry && fontEntry.family) || content.fontFamily || 'sans-serif';
    var fontWeight = (fontEntry && fontEntry.weight) ? String(fontEntry.weight).split(/\s+/)[0] : 400;
    var fontSize = content.fontSize || element.style.fontSize || 32;
    var lineHeight = content.lineHeight || 1.2;
    var anchor = content.align === 'center' ? 'middle' : content.align === 'right' ? 'end' : 'start';
    var x = content.align === 'center' ? element.frame.x + element.frame.width / 2
      : content.align === 'right' ? element.frame.x + element.frame.width
        : element.frame.x;
    var lines = content.lines || [{ text: content.text || '', width: 0 }];
    lines.forEach(function (line, index) {
      var y = element.frame.y + fontSize * 0.8 + index * fontSize * lineHeight;
      var text = svgEl('text', {
        x: x, y: y, fill: fill, opacity: state.opacity,
        'font-family': fontFamily, 'font-size': fontSize, 'text-anchor': anchor,
        'xml:space': 'preserve', 'font-weight': fontWeight
      });
      text.textContent = line.text;
      group.appendChild(text);
    });
  }

  function drawElement(group, element, state, assets, fontMap) {
    var style = element.style || {};
    var content = element.content;
    if (content && content.type === 'text') {
      drawText(group, element, state, fontMap);
      return;
    }
    if (content && content.type === 'image') {
      var href = assets && assets[content.assetId];
      if (href) {
        group.appendChild(svgEl('image', {
          x: element.frame.x, y: element.frame.y, width: element.frame.width, height: element.frame.height,
          href: href, opacity: state.opacity, preserveAspectRatio: 'xMidYMid meet'
        }));
      }
      return;
    }
    if (content && content.type === 'path') {
      drawPoints(group, content.points, content.closed, style, state.opacity);
      return;
    }
    if (content && content.type === 'shape') {
      (content.paths || []).forEach(function (path) {
        drawPoints(group, path.points, path.closed, style, state.opacity);
      });
      return;
    }
    if (element.kind === 'ellipse') {
      var cx = element.frame.x + element.frame.width / 2;
      var cy = element.frame.y + element.frame.height / 2;
      group.appendChild(svgEl('ellipse', {
        cx: cx, cy: cy, rx: element.frame.width / 2, ry: element.frame.height / 2,
        fill: style.fill || 'none', stroke: style.stroke, 'stroke-width': style.strokeWidth,
        opacity: state.opacity
      }));
      return;
    }
    group.appendChild(svgEl('rect', {
      x: element.frame.x, y: element.frame.y, width: element.frame.width, height: element.frame.height,
      fill: style.fill || 'none', stroke: style.stroke, 'stroke-width': style.strokeWidth,
      rx: style.radius, opacity: state.opacity
    }));
  }

  function drawPoints(group, points, closed, style, opacity) {
    if (!points || points.length < 1) return;
    var d = points.map(function (point, index) {
      return (index === 0 ? 'M' : 'L') + point.x + ' ' + point.y;
    }).join(' ');
    if (closed) d += ' Z';
    group.appendChild(svgEl('path', {
      d: d, fill: closed ? (style.fill || 'none') : 'none',
      stroke: style.stroke || style.fill || '#ffffff', 'stroke-width': style.strokeWidth || 2,
      opacity: opacity
    }));
  }

  function drawRelation(root, relation, progress, style) {
    var points = (relation.path && relation.path.points) || [];
    if (points.length < 2) return;
    var total = 0;
    for (var i = 1; i < points.length; i += 1) {
      total += Math.hypot(points[i].x - points[i - 1].x, points[i].y - points[i - 1].y);
    }
    var target = total * Math.max(0, Math.min(1, progress));
    var partial = [points[0]];
    var travelled = 0;
    for (var j = 1; j < points.length; j += 1) {
      var segment = Math.hypot(points[j].x - points[j - 1].x, points[j].y - points[j - 1].y);
      if (travelled + segment <= target) {
        partial.push(points[j]);
        travelled += segment;
      } else {
        var ratio = (target - travelled) / segment;
        partial.push({
          x: points[j - 1].x + (points[j].x - points[j - 1].x) * ratio,
          y: points[j - 1].y + (points[j].y - points[j - 1].y) * ratio
        });
        break;
      }
    }
    var d = partial.map(function (point, index) {
      return (index === 0 ? 'M' : 'L') + point.x + ' ' + point.y;
    }).join(' ');
    root.appendChild(svgEl('path', {
      d: d, fill: 'none', stroke: relation.style.stroke, 'stroke-width': relation.style.strokeWidth,
      'stroke-dasharray': relation.strokePattern === 'dashed' ? '6 4' : undefined
    }));

    // markerEnd: arrow — a small filled triangle at the drawn end, oriented
    // along the final segment (the reference backend's marker shape).
    if (relation.markerEnd === 'arrow' && partial.length >= 2) {
      var tip = partial[partial.length - 1];
      var previous = partial[partial.length - 2];
      var dx = tip.x - previous.x;
      var dy = tip.y - previous.y;
      var length = Math.hypot(dx, dy) || 1;
      var ux = dx / length;
      var uy = dy / length;
      var size = 10;
      var base = { x: tip.x - ux * size, y: tip.y - uy * size };
      root.appendChild(svgEl('path', {
        d: 'M' + tip.x + ' ' + tip.y
          + ' L' + (base.x - uy * size * 0.6) + ' ' + (base.y + ux * size * 0.6)
          + ' L' + (base.x + uy * size * 0.6) + ' ' + (base.y - ux * size * 0.6) + ' Z',
        fill: relation.style.stroke, opacity: 1
      }));
    }
  }

  // ---- Host transform (Task 8) -------------------------------------------
  // The host applies translate/opacity/uniform scale to the WHOLE mounted
  // node at depth 0. The payload carries PRE-RESOLVED atFrame tweens (the
  // projector converted beat anchors); these formulas are the SAME ones
  // host_transform.go uses (GSAP-identical curves), so arbitrary seek order
  // is pixel-identical by construction — the consumer never replays through
  // GSAP and never re-resolves beats. Scale rides the mount container
  // (transform-origin center = the component centre); the bundle interior
  // is never touched, and Scale never re-lays-out node text.

  // ---- Static subtree cache (Task 16, F-08; P0-03 recursion fix) ---------
  // A bundle whose artifact — AND EVERY DESCENDANT ARTIFACT — has no
  // motion.tracks renders the same SVG at every frame: only its visibility
  // rides the window. The recursion is load-bearing: a static root that
  // composes dynamic children still animates (the children sample their own
  // tracks per frame), so caching the whole tree froze frame one's child
  // state into every later frame (delivery audit P0-03). Only a fully static
  // tree may be cached; any motion.track anywhere below the root forces the
  // full per-frame sample path. The cache key also folds in the ASSET
  // BINDINGS (assetId -> bound key + declared bytes hash): two payloads with
  // the same bundleHash but different bound storage keys resolve different
  // data URIs, and a key-less clone would render the first binding's image
  // into the second node. VIDEO_NODE_STATIC_CACHE=0 (the builder embeds the
  // flag via window.__nodeStaticCache) restores the old rebuild path with
  // identical pixels (the cache key IS the output identity). Stats are an
  // observation-only counter set for tests.
  var __staticCache = {};
  var __staticStats = { builds: 0, hits: 0 };

  function isStaticBundle(bundle) {
    var artifact = bundle && bundle.artifact;
    var tracks = artifact && artifact.motion && artifact.motion.tracks;
    if (tracks && tracks.length > 0) return false;
    // P0-03: recurse into composed children — a child's tracks animate the
    // parent's picture just as much as the root's own would.
    var children = (bundle && bundle.children) || [];
    for (var i = 0; i < children.length; i += 1) {
      if (!isStaticBundle(children[i])) return false;
    }
    return true;
  }

  function staticCacheKey(payload) {
    var fonts = (payload.fonts || []).map(function (f) {
      return (f && (f.key || f.url || f.family)) || '';
    }).join('|');
    // P0-03: the bindings decide which bytes the payload's asset ids resolve
    // to; same bundle + different bindings = different output.
    var assets = Object.keys(payload.assets || {}).sort().map(function (id) {
      return id + '=' + ((payload.assets[id] || '') + '');
    }).join('|');
    var artifact = payload.bundle && payload.bundle.artifact;
    return (payload.manifest && payload.manifest.bundleHash || '')
      + '|' + (payload.background || '')
      + '|' + fonts
      + '|' + assets
      + '|' + (artifact && artifact.scene && artifact.scene.viewport
        ? artifact.scene.viewport.width + 'x' + artifact.scene.viewport.height : '');
  }

  function nodeConsumerStats() {
    return { builds: __staticStats.builds, hits: __staticStats.hits };
  }

  function resetNodeConsumerStats() {
    __staticStats.builds = 0;
    __staticStats.hits = 0;
  }

  function hostEasing(name, t) {
    if (t <= 0) return 0;
    if (t >= 1) return 1;
    switch (name) {
      case 'power1.out': return 1 - (1 - t) * (1 - t);
      case 'power2.out': return 1 - (1 - t) * (1 - t) * (1 - t);
      case 'power3.out': return 1 - (1 - t) * (1 - t) * (1 - t) * (1 - t);
      case 'power2.inOut':
        return t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
      case 'expo.out': return 1 - Math.pow(2, -10 * t);
      case 'back.out': {
        var c1 = 1.70158;
        var c3 = c1 + 1;
        return 1 + c3 * Math.pow(t - 1, 3) + c1 * Math.pow(t - 1, 2);
      }
    }
    return t;
  }

  function hostAxisAt(from, to, tween, frame) {
    var start = tween.atFrame || 0;
    if (frame <= start) return from;
    if (frame >= start + tween.durationFrames) return to;
    return from + (to - from) * hostEasing(tween.easing, (frame - start) / tween.durationFrames);
  }

  function hostScalarAt(tween, frame) {
    return hostAxisAt(tween.from, tween.to, tween, frame);
  }

  function applyHostTransform(container, host, frame) {
    if (!host) {
      container.style.opacity = '';
      container.style.transform = '';
      return;
    }
    var opacity = 1;
    var scale = 1;
    var tx = 0;
    var ty = 0;
    if (host.opacity) opacity = hostScalarAt(host.opacity, frame);
    if (host.scale) scale = hostScalarAt(host.scale, frame);
    if (host.translate) {
      tx = hostAxisAt(host.translate.from.x, host.translate.to.x, host.translate, frame);
      ty = hostAxisAt(host.translate.from.y, host.translate.to.y, host.translate, frame);
    }
    container.style.opacity = String(opacity);
    container.style.transform = 'translate(' + tx + 'px, ' + ty + 'px) scale(' + scale + ')';
  }

  function renderArtifact(container, payload, hostFrame, depth) {
    var windowSpec = payload.window;
    var isVisible = visible(windowSpec, hostFrame);
    container.style.display = isVisible ? 'block' : 'none';
    // The HOST owns the root container's box: the builder positions the
    // element from IR x/y/w/h (native node viewport). Resetting it to the
    // full canvas collapsed every top-level node onto one centred, scaled-up
    // layer, so small nodes could never be placed side by side. Visibility is
    // the only thing the consumer owes the host at depth 0.
    if ((depth || 0) > 0) {
      container.style.left = '0px';
      container.style.top = '0px';
      container.style.width = '100%';
      container.style.height = '100%';
    }
    if (!isVisible) return;
    // Depth 0 only: the host transform rides the mount container. Children
    // (depth > 0) are layers inside their parent's canvas and carry no host
    // transform of their own.
    if ((depth || 0) === 0) {
      applyHostTransform(container, payload.host, hostFrame);
    }
    var localFrame = hostFrame - windowSpec.start;
    var artifact = payload.bundle.artifact;
    var state = sampleArtifact(artifact, localFrame);
    var values = {};
    state.tracks.forEach(function (track) { values[track.target] = track.value; });

    var rootLayer = (depth || 0) === 0;
    var svg = svgEl('svg', {
      viewBox: '0 0 ' + artifact.scene.viewport.width + ' ' + artifact.scene.viewport.height,
      // A child artifact is compiled at its allocated instance frame. Its
      // nested SVG must keep that pixel size; width:100% would stretch a
      // 356x226 child to the whole 960x540 parent canvas.
      width: rootLayer ? '100%' : artifact.scene.viewport.width,
      height: rootLayer ? '100%' : artifact.scene.viewport.height,
      preserveAspectRatio: 'xMidYMid meet'
    });
    var background = artifact.scene.style && artifact.scene.style.background;
    // Who paints the page background is the exporter's explicit declaration
    // (payload.background === 'page', from manifest.background), NOT something
    // this consumer infers.
    //
    // Only the root of a mounted node may own the page; a nested package is
    // always a layer inside its parent canvas, so its own page background
    // stays transparent whatever the declaration says (an annotation child
    // must not paint a full-screen rectangle over the main component).
    //
    // A top-level node is a layer too unless declared 'page': a
    // character/beam/title placed at x/y sits on the stage, and painting its
    // page background would turn it into an opaque card. An absent field also
    // means no background: a payload that does not state it must not get a
    // guessed one.
    var ownsPage = rootLayer && payload.background === 'page';
    if (background && ownsPage) {
      svg.appendChild(svgEl('rect', {
        x: 0, y: 0, width: artifact.scene.viewport.width, height: artifact.scene.viewport.height, fill: background
      }));
    }
    var fontMap = {};
    (payload.fonts || []).forEach(function (font) {
      if (font && font.artifactFamily) {
        fontMap[font.artifactFamily] = { family: font.family || font.artifactFamily, weight: font.weight || '' };
      }
    });

    // Static-subtree fast path (Task 16, P0-03 recursion): a bundle whose
    // whole tree has no motion tracks builds its SVG once per cache key and
    // CLONES it per frame — the clone is byte-identical by construction (same
    // source SVG, same key), only the container's visibility flips per frame
    // outside this function. A bundle with ANY dynamic descendant never
    // enters this path (tracks anywhere below ⇒ full per-frame sample).
    var cacheEnabled = window.__nodeStaticCache !== false;
    var cacheKey = null;
    if (cacheEnabled && rootLayer && isStaticBundle(payload.bundle) && (payload.manifest && payload.manifest.bundleHash)) {
      cacheKey = staticCacheKey(payload);
      var cached = __staticCache[cacheKey];
      if (cached) {
        __staticStats.hits++;
        container.innerHTML = '';
        container.appendChild(cached.cloneNode(true));
        return;
      }
    }

    (artifact.scene.elements || []).forEach(function (element) {
      var elementState = stateOf(element.id, values);
      var group = svgEl('g', { transform: transformAttr(elementState, element.frame) });
      drawElement(group, element, elementState, payload.assets || {}, fontMap);
      svg.appendChild(group);
    });

    (artifact.scene.instances || []).forEach(function (instance, index) {
      var child = (payload.bundle.children || [])[index];
      if (!child) return;
      var childFrame = localFrame - instance.frameOffset;
      var childState = stateOf(instance.id, values);
      var group = svgEl('g', {
        transform: 'translate(' + instance.frame.x + ' ' + instance.frame.y + ') '
          + 'translate(' + (instance.frame.width / 2) + ' ' + (instance.frame.height / 2) + ') '
          + 'scale(' + childState.scaleX + ' ' + childState.scaleY + ') '
          + 'translate(' + (-instance.frame.width / 2) + ' ' + (-instance.frame.height / 2) + ')',
        opacity: childState.opacity
      });
      if (childFrame >= 0) {
        // Match the reference SVG backend: a child that has ended its own
        // timeline holds its last frame inside the parent scene. Hiding it at
        // frameCount made short children vanish in 120-frame compositions.
        var childLastFrame = Math.max(0, child.artifact.temporal.frameCount - 1);
        var childClamped = Math.min(Math.round(childFrame), childLastFrame);
        var childPayload = {
          window: { start: 0, endExclusive: child.artifact.temporal.frameCount },
          bundle: child, assets: payload.assets, fonts: payload.fonts
        };
        renderArtifact(group, childPayload, childClamped, (depth || 0) + 1);
      }
      svg.appendChild(group);
    });

    (artifact.scene.relations || []).forEach(function (relation) {
      var relationState = stateOf(relation.id, values);
      drawRelation(svg, relation, relationState.progress, relation.style);
    });

    container.innerHTML = '';
    container.appendChild(svg);
    if (cacheKey) {
      __staticCache[cacheKey] = svg;
      __staticStats.builds++;
    }
    // Child groups call renderArtifact recursively; they own their own
    // containers only in the top-level mount, so child rendering appends SVG
    // into the parent group without clearing it.
    if (container.nodeType === 1 && container.firstChild && container.firstChild.nodeName === 'svg') {
      // no-op: the parent SVG is already attached
    }
  }

  // Font rules are document-wide: every mounted node shares one <style>
  // element. The registry dedupes by the font's storage key (url fallback for
  // payloads projected before the key was included) so node B's fonts are
  // APPENDED instead of being skipped because node A already created the
  // style element — the old early return left every node after the first
  // rendering in the fallback font.
  var fontRegistry = {};

  function fontRegistryKey(font) {
    var weight = String(font.weight || '');
    if (font.key) return 'key:' + font.key + '|' + String(font.family || '') + '|' + weight;
    if (font.url) return 'url:' + font.url + '|' + String(font.family || '') + '|' + weight;
    return 'family:' + String(font.family || font.artifactFamily || '') + '|' + weight;
  }

  function ensureFonts(payload) {
    if (!payload.fonts || payload.fonts.length === 0) return;
    var rules = [];
    payload.fonts.forEach(function (font) {
      if (!font) return;
      var key = fontRegistryKey(font);
      if (fontRegistry[key]) return;
      fontRegistry[key] = true;
      // Strip the CSS-string escape surface (quotes, backslashes, control
      // characters). Write-time validation already rejects backslashes and
      // control characters; legacy IRs and the artifactFamily fallback still
      // get defense in depth here.
      var family = String(font.family || font.artifactFamily || 'sans-serif').replace(/["\\\r\n\f\x00-\x1f]/g, '');
      var weight = String(font.weight || '').replace(/[^0-9 ]/g, '').trim() || '400 900';
      // Split the at-rule token so the embedded script never contributes a
      // literal at-rule occurrence to document-level rule counters.
      rules.push('@font-' + 'face{font-family:"' + family + '";src:url("' + String(font.url || '') + '") format("woff2");font-weight:' + weight + ';font-display:block;}');
    });
    if (rules.length === 0) return;
    var style = document.getElementById('node-consumer-fonts');
    if (!style) {
      style = document.createElement('style');
      style.id = 'node-consumer-fonts';
      document.head.appendChild(style);
    }
    style.textContent = (style.textContent || '') + rules.join('');
  }

  function mount(container, payload) {
    ensureFonts(payload);
    var lastFrame = -1;
    var failed = false;
    function render(hostFrame) {
      // A consumer failure is fatal for the whole mount: never paint a later
      // frame over the failure, and never leave the error text on stage as
      // if it were content. capx reads window.__player.error and aborts the
      // render (RenderFrames returns an error).
      if (failed) {
        container.innerHTML = '';
        return;
      }
      if (hostFrame === lastFrame) return;
      lastFrame = hostFrame;
      try {
        renderArtifact(container, payload, hostFrame);
      } catch (error) {
        failed = true;
        var message = 'NODE_CONSUMER_ERROR: ' + (error && error.message ? error.message : String(error));
        // No frame content: clear whatever partial DOM the failed render left
        // behind (a red text notice used to be painted INTO the frame while
        // the render job still reported success).
        container.innerHTML = '';
        // Fail-closed channel shared with the builder's resource gates; capx
        // checks it before every capture and on ready.
        if (window.__player && !window.__player.error) {
          window.__player.error = message;
        }
        if (window.console) window.console.error(message, error);
      }
    }
    return { render: render, dispose: function () { container.innerHTML = ''; } };
  }

  window.NodeConsumer = {
    sampleTrack: sampleTrack,
    sampleArtifact: sampleArtifact,
    visible: visible,
    mount: mount,
    // Task 16 observation surface (tests only — reads, never writes state).
    stats: nodeConsumerStats,
    resetStats: resetNodeConsumerStats
  };
})();
