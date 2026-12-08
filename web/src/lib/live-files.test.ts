import { describe, expect, it } from 'vitest';
import {
  countLines,
  findLiveFile,
  latestStreamingFile,
  stepLiveFiles,
  utf8ByteLength,
  type LiveFile,
} from '@/lib/live-files';

describe('countLines & utf8ByteLength', () => {
  it('counts lines matching Go CountLines semantics', () => {
    expect(countLines('')).toBe(0);
    expect(countLines('\n')).toBe(1);
    expect(countLines('hello')).toBe(1);
    expect(countLines('hello\n')).toBe(1);
    expect(countLines('a\nb')).toBe(2);
    expect(countLines('a\nb\n')).toBe(2);
  });

  it('counts UTF-8 byte lengths including CJK and emoji', () => {
    expect(utf8ByteLength('')).toBe(0);
    expect(utf8ByteLength('abc')).toBe(3);
    expect(utf8ByteLength('中文')).toBe(6);
    expect(utf8ByteLength('😀')).toBe(4);
  });
});

describe('stepLiveFiles', () => {
  it('transitions from pathless skeleton to streaming write_file to done snapshot', () => {
    let files: LiveFile[] = [];
    files = stepLiveFiles(files, { callId: 'tool-1', tool: 'write_file', op: 'create', status: 'running' });
    expect(files).toHaveLength(1);
    expect(files[0].key).toBe('tool-1');
    expect(files[0].path).toBe('');
    expect(files[0].status).toBe('running');
    expect(latestStreamingFile(files)).toBeNull(); // still skeleton with no path/content

    files = stepLiveFiles(files, {
      callId: 'tool-1',
      tool: 'write_file',
      path: 'viz/demo.html',
      op: 'create',
      status: 'running',
      delta: '<div>hi\n',
    });
    expect(files).toHaveLength(1);
    expect(files[0].key).toBe('viz/demo.html');
    expect(files[0].content).toBe('<div>hi\n');
    expect(files[0].lines).toBe(1);
    expect(latestStreamingFile(files)?.key).toBe('viz/demo.html');

    files = stepLiveFiles(files, {
      callId: 'tool-1',
      tool: 'write_file',
      path: 'viz/demo.html',
      op: 'create',
      status: 'running',
      delta: 'world</div>',
    });
    expect(files[0].content).toBe('<div>hi\nworld</div>');
    expect(files[0].lines).toBe(2);

    files = stepLiveFiles(files, {
      callId: 'tool-1',
      tool: 'write_file',
      path: 'viz/demo.html',
      op: 'create',
      status: 'done',
      content: '<div>hi\nworld</div>',
      byteSize: 19,
      lines: 2,
    });
    expect(files[0].status).toBe('done');
    expect(files[0].hasSnapshot).toBe(true);
    expect(files[0].byteSize).toBe(19);
    expect(latestStreamingFile(files)).toBeNull();
  });

  it('merges chunked write_file(append: true) into the same path even when path decodes later', () => {
    let files: LiveFile[] = [];
    files = stepLiveFiles(files, {
      callId: 'tool-1',
      tool: 'write_file',
      path: 'big.html',
      op: 'create',
      status: 'done',
      content: '<div>part1\n',
      byteSize: 11,
      lines: 1,
    });

    // Step 2 starts without path yet
    files = stepLiveFiles(files, { callId: 'tool-2', tool: 'write_file', op: 'create', status: 'running' });
    expect(files).toHaveLength(2);

    // Path decodes and append:true arrives -> merges into big.html preserving baseContent
    files = stepLiveFiles(files, {
      callId: 'tool-2',
      tool: 'write_file',
      path: 'big.html',
      op: 'update',
      append: true,
      status: 'running',
      delta: 'part2</div>',
    });
    expect(files).toHaveLength(1);
    expect(files[0].key).toBe('big.html');
    expect(files[0].append).toBe(true);
    expect(files[0].hasSnapshot).toBe(true);
    expect(files[0].content).toBe('<div>part1\npart2</div>');
    expect(files[0].lines).toBe(2);

    // Final done snapshot commits full content
    files = stepLiveFiles(files, {
      callId: 'tool-2',
      tool: 'write_file',
      path: 'big.html',
      op: 'create',
      append: true,
      status: 'done',
      content: '<div>part1\npart2</div>',
    });
    expect(files[0].status).toBe('done');
    expect(files[0].op).toBe('create');
    expect(files[0].content).toBe('<div>part1\npart2</div>');
  });

  it('handles edit_file patch streaming, failure rollback, and retry commit cleanly', () => {
    let files: LiveFile[] = [];
    files = stepLiveFiles(files, {
      callId: 'tool-1',
      tool: 'write_file',
      path: 'chart.html',
      op: 'create',
      status: 'done',
      content: '<h1>v1</h1>',
    });

    // Edit starts streaming patchText while preserving baseContent
    files = stepLiveFiles(files, {
      callId: 'tool-2',
      tool: 'edit_file',
      path: 'chart.html',
      op: 'update',
      status: 'running',
      delta: '<h1>v2</h1>',
    });
    expect(files).toHaveLength(1);
    expect(files[0].tool).toBe('edit_file');
    expect(files[0].content).toBe('<h1>v1</h1>');
    expect(files[0].patchText).toBe('<h1>v2</h1>');
    expect(files[0].patchBytes).toBe(11);
    expect(files[0].patchLines).toBe(1);
    expect(files[0].hasSnapshot).toBe(true);

    // Edit fails -> baseContent remains intact and error is recorded
    files = stepLiveFiles(files, {
      callId: 'tool-2',
      tool: 'edit_file',
      path: 'chart.html',
      op: 'update',
      status: 'failed',
      error: '未找到匹配的 old_text',
    });
    expect(files[0].status).toBe('failed');
    expect(files[0].content).toBe('<h1>v1</h1>');
    expect(files[0].patchText).toBe('');
    expect(files[0].error).toBe('未找到匹配的 old_text');

    // Retry succeeds -> error clears and full updated content replaces content
    files = stepLiveFiles(files, {
      callId: 'tool-3',
      tool: 'edit_file',
      path: 'chart.html',
      op: 'update',
      status: 'done',
      content: '<h1>v2</h1>',
    });
    expect(files[0].status).toBe('done');
    expect(files[0].error).toBeUndefined();
    expect(files[0].content).toBe('<h1>v2</h1>');
    expect(findLiveFile(files, 'chart.html')?.content).toBe('<h1>v2</h1>');
  });
});
