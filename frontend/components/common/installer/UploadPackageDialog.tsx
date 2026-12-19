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

import {useState} from 'react';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {Button} from '@/components/ui/button';
import {Input} from '@/components/ui/input';
import {Label} from '@/components/ui/label';
import {Progress} from '@/components/ui/progress';
import {FileUpload} from '@/components/ui/file-upload';
import {OfflineManualGuide} from '@/components/common/layout/OfflineManualGuide';
import type {StoragePathsInfo} from '@/lib/services/installer';
import {CircleAlert} from 'lucide-react';
import {useTranslations} from 'next-intl';
import {
  extractSeatunnelVersionFromPackageFileName,
  isRecommendedSeatunnelVersionFormat,
} from '@/lib/services/installer/package-version';

interface UploadPackageDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onUpload: (
    file: File,
    version: string,
    sourceFile?: File,
    onProgress?: (percent: number) => void,
  ) => Promise<void>;
  existingLocalVersions: string[];
  storagePaths?: StoragePathsInfo;
}

export function UploadPackageDialog({
  open,
  onOpenChange,
  onUpload,
  existingLocalVersions,
  storagePaths,
}: UploadPackageDialogProps) {
  const t = useTranslations();
  const [file, setFile] = useState<File | null>(null);
  const [sourceFile, setSourceFile] = useState<File | null>(null);
  const [version, setVersion] = useState('');
  const [uploading, setUploading] = useState(false);
  const [progress, setProgress] = useState(0);
  const [error, setError] = useState<string | null>(null);

  const handleFileSelect = (selectedFile: File | null) => {
    setFile(selectedFile);
    setError(null);
    if (!selectedFile) {
      return;
    }
    const extractedVersion = extractSeatunnelVersionFromPackageFileName(
      selectedFile.name,
    );
    if (extractedVersion) {
      setVersion(extractedVersion);
    }
  };

  const handleUpload = async () => {
    if (!file || !version) {
      setError(t('installer.pleaseSelectFileAndVersion'));
      return;
    }

    if (!file.name.endsWith('.tar.gz')) {
      setError(t('installer.invalidFileFormat'));
      return;
    }

    try {
      setUploading(true);
      setProgress(0);
      setError(null);

      await onUpload(file, version, sourceFile || undefined, (percent) => {
        setProgress(percent);
      });

      setProgress(100);

      setTimeout(() => {
        setFile(null);
        setSourceFile(null);
        setVersion('');
        setProgress(0);
        onOpenChange(false);
      }, 500);
    } catch (err) {
      setError(
        err instanceof Error ? err.message : t('installer.uploadFailed'),
      );
    } finally {
      setUploading(false);
    }
  };

  const handleOpenChange = (nextOpen: boolean) => {
    if (!nextOpen) {
      setFile(null);
      setSourceFile(null);
      setVersion('');
      setProgress(0);
      setError(null);
    }
    onOpenChange(nextOpen);
  };

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className='sm:max-w-[500px]' aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle>{t('installer.uploadPackage')}</DialogTitle>
        </DialogHeader>
        <OfflineManualGuide
          serverPath={storagePaths?.packages_dir}
          examples={['apache-seatunnel-<version>-bin.tar.gz', 'apache-seatunnel-<version>-src.tar.gz']}
          cliCommand='stx package upload <file> --version <version> --confirm'
        />

        <div className='space-y-4 py-4'>

          <FileUpload
            variant='dropzone'
            accept='.tar.gz'
            value={file}
            uploading={uploading}
            emptyLabel={t('installer.dragDropOrClick')}
            emptyHint={t('installer.supportedFormat')}
            data-testid='upload-package-bin'
            onFileChange={handleFileSelect}
          />

          <div className='space-y-2'>
            <Label htmlFor='source-file'>
              {t('installer.sourcePackageOptional')}
            </Label>
            <FileUpload
              id='source-file'
              variant='input'
              accept='.tar.gz'
              value={sourceFile}
              uploading={uploading}
              showSelectedFile={false}
              data-testid='upload-package-source'
              onFileChange={setSourceFile}
            />
            <p className='text-xs text-muted-foreground'>

              {t('installer.sourcePackageHint')}
            </p>
          </div>

          <div className='space-y-2'>
            <Label htmlFor='version'>{t('installer.version')}</Label>
            <Input
              id='version'
              value={version}
              onChange={(e) => setVersion(e.target.value)}
              placeholder={
                existingLocalVersions[0]
                  ? `e.g., ${existingLocalVersions[0]}`
                  : 'e.g., 2.x.y'
              }
              disabled={uploading}
            />
            <p className='text-xs text-muted-foreground'>
              {t('installer.versionHint')}
            </p>
            {version.trim() && !isRecommendedSeatunnelVersionFormat(version) ? (
              <p className='text-xs text-amber-600 dark:text-amber-400'>
                {t('installer.offlineImportVersionFormatWarning')}
              </p>
            ) : null}
          </div>

          {uploading && (
            <div className='space-y-2'>
              <Progress value={progress} />
              <p className='text-sm text-center text-muted-foreground'>
                {t('installer.uploading')} {progress}%
              </p>
            </div>
          )}

          {error && (
            <div className='flex items-center gap-2 text-destructive text-sm'>
              <CircleAlert className='h-4 w-4' />
              {error}
            </div>
          )}
        </div>

        <DialogFooter>
          <Button
            variant='outline'
            onClick={() => handleOpenChange(false)}
            disabled={uploading}
          >
            {t('common.cancel')}
          </Button>
          <Button
            onClick={handleUpload}
            disabled={!file || !version || uploading}
          >
            {uploading ? t('installer.uploading') : t('installer.upload')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
