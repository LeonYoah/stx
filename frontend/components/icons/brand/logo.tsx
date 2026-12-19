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

import {withAppBasePath} from '@/lib/app-path';
import Image from 'next/image';

interface BrandImageProps {
  className?: string;
  priority?: boolean;
}

const BRAND_ASSET_VERSION = 'qingluan-chosen-transparent-1';

function STXLogo({className, priority = false}: BrandImageProps) {
  return (
    <Image
      src={withAppBasePath('/brand/stx-logo.png')}
      alt='STX'
      width={752}
      height={390}
      className={className}
      priority={priority}
      draggable={false}
      unoptimized
      data-brand-version={BRAND_ASSET_VERSION}
    />
  );
}

function STXLogoDark({className, priority = false}: BrandImageProps) {
  return (
    <Image
      src={withAppBasePath('/brand/stx-logo-dark.png')}
      alt='STX'
      width={752}
      height={391}
      className={className}
      priority={priority}
      draggable={false}
      unoptimized
      data-brand-version={BRAND_ASSET_VERSION}
    />
  );
}

function STXMark({className, priority = false}: BrandImageProps) {
  return (
    <Image
      src={withAppBasePath('/brand/stx-mark.png')}
      alt=''
      width={866}
      height={655}
      className={className}
      priority={priority}
      draggable={false}
      unoptimized
      data-brand-version={BRAND_ASSET_VERSION}
    />
  );
}

export {STXLogo, STXLogoDark, STXMark};
