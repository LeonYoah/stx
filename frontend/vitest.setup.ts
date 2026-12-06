/*
 * Licensed to the Apache Software Foundation (ASF) under one or more
 * contributor license agreements.  See the NOTICE file distributed with
 * this work for additional information regarding copyright ownership.
 * The ASF licenses this file to You under the Apache License, Version 2.0
 * (the "License"); you may not use this file except in compliance with
 * the License.  You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import '@testing-library/jest-dom';

const nativeDispatchEvent = window.EventTarget.prototype.dispatchEvent;

window.EventTarget.prototype.dispatchEvent = function dispatchEvent(
  this: EventTarget,
  event: Event,
) {
  if (typeof document === 'undefined' || typeof window === 'undefined') {
    return true;
  }
  const ownerDocument = (this as Partial<Node>).ownerDocument;
  if (ownerDocument && ownerDocument !== document) {
    return true;
  }
  const targetWindow = ownerDocument ? ownerDocument.defaultView : window;
  if (!targetWindow) {
    return true;
  }
  const sourceEvent = event;
  const eventForTarget =
    event instanceof targetWindow.Event
      ? event
      : new targetWindow.CustomEvent(sourceEvent.type, {
          bubbles: sourceEvent.bubbles,
          cancelable: sourceEvent.cancelable,
          composed: sourceEvent.composed,
          detail: (sourceEvent as CustomEvent).detail,
        });
  return nativeDispatchEvent.call(this, eventForTarget);
};

class ObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
  takeRecords() {
    return [];
  }
}
if (typeof globalThis.IntersectionObserver === 'undefined') {
  globalThis.IntersectionObserver =
    ObserverStub as unknown as typeof IntersectionObserver;
}
if (typeof globalThis.ResizeObserver === 'undefined') {
  globalThis.ResizeObserver =
    ObserverStub as unknown as typeof ResizeObserver;
}

if (typeof Element !== 'undefined' && !Element.prototype.hasPointerCapture) {
  Element.prototype.hasPointerCapture = () => false;
  Element.prototype.setPointerCapture = () => {};
  Element.prototype.releasePointerCapture = () => {};
}
if (typeof Element !== 'undefined' && !Element.prototype.scrollIntoView) {
  Element.prototype.scrollIntoView = () => {};
}
