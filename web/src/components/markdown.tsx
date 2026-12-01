import ReactMarkdown, { defaultUrlTransform } from 'react-markdown';
import rehypeHighlight from 'rehype-highlight';
import rehypeRaw from 'rehype-raw';
import rehypeSanitize from 'rehype-sanitize';
import rehypeSlug from 'rehype-slug';
import remarkGfm from 'remark-gfm';
import remarkMath from 'remark-math';
import type { Components, Options } from 'react-markdown';
import type { Ref } from 'react';
import { common } from 'lowlight';
import dart from 'highlight.js/lib/languages/dart';
import dockerfile from 'highlight.js/lib/languages/dockerfile';
import elixir from 'highlight.js/lib/languages/elixir';
import groovy from 'highlight.js/lib/languages/groovy';
import haskell from 'highlight.js/lib/languages/haskell';
import http from 'highlight.js/lib/languages/http';
import nginx from 'highlight.js/lib/languages/nginx';
import powershell from 'highlight.js/lib/languages/powershell';
import protobuf from 'highlight.js/lib/languages/protobuf';
import scala from 'highlight.js/lib/languages/scala';
import { CodeBlock } from '@/components/code-block';
import { rehypeMath } from '@/lib/tex';
import { cn } from '@/lib/utils';

// highlight.js's common set already covers go, rust, sql, yaml, bash and the
// like; these add other languages course text often uses.
const languages = { ...common, dart, dockerfile, elixir, groovy, haskell, http, nginx, powershell, protobuf, scala };

// resolve turns a reference relative to the Markdown file into a URL; links
// that already carry a scheme or are absolute stay as they are.
function resolver(base?: string) {
  return (url: string) => {
    const safe = defaultUrlTransform(url);
    if (!base || !safe || /^[a-z][a-z0-9+.-]*:|^\/|^#/i.test(safe)) return safe;
    return new URL(safe, new URL(base, location.origin)).pathname;
  };
}

// defaults stay the same components across renders, so a re-render keeps the
// rendered nodes (annotations are anchored to them) instead of remounting
const defaults: Components = {
  a: ({ node: _n, ...p }) => <a {...p} target={p.href?.startsWith('#') ? undefined : '_blank'} rel="noreferrer" />,
  pre: CodeBlock,
  img: ({ node: _n, ...p }) => <img {...p} loading="lazy" alt={p.alt || ''} />,
};

const highlight: NonNullable<Options['rehypePlugins']>[number] = [rehypeHighlight, { detect: false, ignoreMissing: true, languages }];
const plain: Options['rehypePlugins'] = [rehypeRaw, rehypeSanitize, rehypeSlug, highlight];
// with formulas: drawn after sanitizing (KaTeX writes them), then read.
// unified runs a plugin used twice only once, so the second read is a
// plugin of its own.
const readFormulas: typeof rehypeRaw = (...args) => rehypeRaw(...args);
const withMath: Options['rehypePlugins'] = [rehypeRaw, rehypeSanitize, rehypeMath, readFormulas, rehypeSlug, highlight];

// Markdown renders course text like a documentation site. Raw HTML in the
// text is allowed but sanitized, since course text comes from uploaders.
// remarkPlugins come after GitHub Markdown's. math draws $…$ and $$…$$ as
// formulas: the assistant's replies, not course text, where a $ is a $.
export function Markdown({ text, base, className, components, rootRef, remarkPlugins, math }: {
  text: string; base?: string; className?: string; components?: Components; rootRef?: Ref<HTMLDivElement>; remarkPlugins?: Options['remarkPlugins']; math?: boolean;
}) {
  const remark = [remarkGfm, ...(math ? [remarkMath] : []), ...(remarkPlugins ?? [])];
  return (
    <div className={cn('prose', className)} ref={rootRef}>
      <ReactMarkdown
        remarkPlugins={remark}
        rehypePlugins={math ? withMath : plain}
        urlTransform={resolver(base)}
        components={components ? { ...defaults, ...components } : defaults}
      >
        {text}
      </ReactMarkdown>
    </div>
  );
}
