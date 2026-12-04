import { describe, expect, it } from 'vitest';
import { bytesToMBInput, formatStorageBytes, nextStorageSort, parseQuotaMB, storageSortQuery } from './admin-storage';

describe('formatStorageBytes', () => {
  it('formats zero, bytes, KB, MB and GB concisely', () => {
    expect(formatStorageBytes(0)).toBe('0 B');
    expect(formatStorageBytes(512)).toBe('512 B');
    expect(formatStorageBytes(1536)).toBe('1.5 KB');
    expect(formatStorageBytes(50 * 1024 * 1024)).toBe('50 MB');
    expect(formatStorageBytes(12.34 * 1024 * 1024)).toBe('12.3 MB');
    expect(formatStorageBytes(2 * 1024 * 1024 * 1024)).toBe('2 GB');
  });
});

describe('parseQuotaMB and bytesToMBInput', () => {
  it('parses valid non-negative MB values to integer bytes', () => {
    expect(parseQuotaMB('0')).toBe(0);
    expect(parseQuotaMB('50')).toBe(50 * 1024 * 1024);
    expect(parseQuotaMB(' 1.5 ')).toBe(Math.round(1.5 * 1024 * 1024));
  });

  it('rejects empty, negative, or non-numeric inputs', () => {
    expect(parseQuotaMB('')).toBeNull();
    expect(parseQuotaMB('   ')).toBeNull();
    expect(parseQuotaMB('-5')).toBeNull();
    expect(parseQuotaMB('abc')).toBeNull();
    expect(parseQuotaMB('Infinity')).toBeNull();
  });

  it('formats bytes to clean MB input strings', () => {
    expect(bytesToMBInput(0)).toBe('0');
    expect(bytesToMBInput(50 * 1024 * 1024)).toBe('50');
    expect(bytesToMBInput(Math.round(1.5 * 1024 * 1024))).toBe('1.5');
  });
});

describe('storage sort cycle', () => {
  it('cycles default -> storage_desc -> storage_asc -> default', () => {
    expect(nextStorageSort('default')).toBe('storage_desc');
    expect(nextStorageSort('storage_desc')).toBe('storage_asc');
    expect(nextStorageSort('storage_asc')).toBe('default');
  });

  it('builds query strings for each sort mode', () => {
    expect(storageSortQuery('default')).toBe('');
    expect(storageSortQuery('storage_desc')).toBe('?sort=storage_desc');
    expect(storageSortQuery('storage_asc')).toBe('?sort=storage_asc');
  });
});
