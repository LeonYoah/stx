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

'use client';

import {useRef, useState, type ReactElement} from 'react';

import {HELP_HINT_DELAY_MS} from '@/components/common/HelpHint';
import {Tooltip, TooltipContent, TooltipTrigger} from '@/components/ui/tooltip';

interface DisabledReasonTooltipProps {
  reason?: string | null;
  children: ReactElement;
}

export function DisabledReasonTooltip({
  reason,
  children,
}: DisabledReasonTooltipProps) {
  const [open, setOpen] = useState(false);
  const touchTapRef = useRef(false);
  return (
    <Tooltip
      delayDuration={HELP_HINT_DELAY_MS}
      open={Boolean(reason) && open}
      onOpenChange={setOpen}
    >
      <TooltipTrigger
        asChild
        onPointerDown={(event) => {
          touchTapRef.current = event.pointerType === 'touch';
          if (reason && touchTapRef.current) {
            setOpen((prev) => !prev);
          }
        }}
        onPointerLeave={(event) => {
          if (event.pointerType === 'touch') {
            event.preventDefault();
          }
        }}
        onClick={(event) => {
          if (touchTapRef.current) {
            touchTapRef.current = false;
            event.preventDefault();
          }
        }}
      >
        {children}
      </TooltipTrigger>
      {reason ? (
        <TooltipContent className='max-w-xs text-xs leading-relaxed'>
          {reason}
        </TooltipContent>
      ) : null}
    </Tooltip>
  );
}
