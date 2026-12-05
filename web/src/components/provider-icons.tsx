// Crisp monochrome SVG marks for the 8 official providers + custom endpoint.
// Uses currentColor so marks inherit light/dark theme ink automatically.
export function ProviderIcon({ id, size = 20 }: { id: string; size?: number }) {
  const common = {
    width: size,
    height: size,
    viewBox: '0 0 24 24',
    fill: 'none',
    'aria-hidden': true as const,
  };

  switch (id) {
    case 'deepseek':
      return (
        <svg {...common}>
          <path
            d="M4.5 14.5C4.5 9.8 8.3 6 13 6c2.7 0 5.1 1.2 6.7 3.2-1.4-.5-2.9-.3-4.1.6 1.9.7 3.1 2.4 3.4 4.4-1.5-1.1-3.3-1.4-5-.9-1.9.6-3.2 2.2-3.5 4.2-3.4-.2-6-1.4-6-3z"
            stroke="currentColor"
            strokeWidth="1.7"
            strokeLinejoin="round"
          />
          <circle cx="11.5" cy="10.5" r="1.1" fill="currentColor" />
        </svg>
      );
    case 'openai':
      return (
        <svg {...common}>
          <circle cx="12" cy="12" r="3.2" stroke="currentColor" strokeWidth="1.6" />
          <path
            d="M12 3.5v4M19.4 7.75l-3.46 2M19.4 16.25l-3.46-2M12 20.5v-4M4.6 16.25l3.46-2M4.6 7.75l3.46 2"
            stroke="currentColor"
            strokeWidth="1.6"
            strokeLinecap="round"
          />
          <circle cx="12" cy="12" r="8.2" stroke="currentColor" strokeWidth="1.3" strokeDasharray="3 3" />
        </svg>
      );
    case 'anthropic':
      return (
        <svg {...common}>
          <path d="M9.2 19L4.8 5h3.1l4.4 14H9.2z" stroke="currentColor" strokeWidth="1.6" strokeLinejoin="round" />
          <path d="M16.1 19L11.7 5h3.1l4.4 14h-3.1z" stroke="currentColor" strokeWidth="1.6" strokeLinejoin="round" />
        </svg>
      );
    case 'gemini':
      return (
        <svg {...common}>
          <path
            d="M12 3c.7 5.2 3.8 8.3 9 9-5.2.7-8.3 3.8-9 9-.7-5.2-3.8-8.3-9-9 5.2-.7 8.3-3.8 9-9z"
            stroke="currentColor"
            strokeWidth="1.7"
            strokeLinejoin="round"
          />
        </svg>
      );
    case 'glm':
      return (
        <svg {...common}>
          <rect x="4" y="4" width="16" height="16" rx="3.5" stroke="currentColor" strokeWidth="1.6" />
          <path d="M8.5 9h7l-7 6h7" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      );
    case 'kimi':
      return (
        <svg {...common}>
          <path
            d="M15.8 4.6a7.8 7.8 0 104.2 13.3 6.5 6.5 0 01-4.2-13.3z"
            stroke="currentColor"
            strokeWidth="1.7"
            strokeLinejoin="round"
          />
          <circle cx="17.5" cy="7" r="1.2" fill="currentColor" />
        </svg>
      );
    case 'minimax':
      return (
        <svg {...common}>
          <path
            d="M4.5 17V7l4.5 5 3-3.5L15 12l4.5-5v10"
            stroke="currentColor"
            strokeWidth="1.7"
            strokeLinecap="round"
            strokeLinejoin="round"
          />
        </svg>
      );
    case 'qwen':
      return (
        <svg {...common}>
          <polygon
            points="12,3.5 19.5,7.8 19.5,16.2 12,20.5 4.5,16.2 4.5,7.8"
            stroke="currentColor"
            strokeWidth="1.6"
            strokeLinejoin="round"
          />
          <circle cx="12" cy="12" r="2.7" stroke="currentColor" strokeWidth="1.6" />
        </svg>
      );
    default:
      return (
        <svg {...common}>
          <path d="M7 8l-4 4 4 4M17 8l4 4-4 4M13.5 6l-3 12" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      );
  }
}
