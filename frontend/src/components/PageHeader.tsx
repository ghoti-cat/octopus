import type { ReactNode } from 'react';
import { Link as RouterLink } from 'react-router-dom';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import ArrowBackIcon from '@mui/icons-material/ArrowBack';

interface PageHeaderProps {
  title: string;
  subtitle?: string;
  subtitlePlacement?: 'below' | 'inline';
  backLink?: { to: string; label: string };
  actions?: ReactNode;
}

export function PageHeader({
  title,
  subtitle,
  subtitlePlacement = 'below',
  backLink,
  actions,
}: PageHeaderProps) {
  return (
    <Stack
      direction={{ xs: 'column', sm: 'row' }}
      justifyContent="space-between"
      alignItems={{ xs: 'flex-start', sm: 'center' }}
      spacing={2}
      sx={{ mb: 3 }}
    >
      <Box sx={{ minWidth: 0 }}>
        <Stack
          direction="row"
          spacing={subtitlePlacement === 'inline' ? 1.5 : 1}
          alignItems="center"
          flexWrap="wrap"
          useFlexGap
        >
          {backLink && (
            <Button
              component={RouterLink}
              to={backLink.to}
              variant="text"
              size="small"
              startIcon={<ArrowBackIcon />}
              sx={{ px: 0.75, minWidth: 0 }}
            >
              {backLink.label}
            </Button>
          )}
          <Typography variant="h5" sx={{ overflowWrap: 'anywhere' }}>
            {title}
          </Typography>
          {subtitle && subtitlePlacement === 'inline' && (
            <Typography variant="body2" color="text.secondary" sx={{ overflowWrap: 'anywhere' }}>
              {subtitle}
            </Typography>
          )}
        </Stack>
        {subtitle && subtitlePlacement === 'below' && (
          <Typography
            variant="body2"
            color="text.secondary"
            sx={{ mt: 0.5, overflowWrap: 'anywhere' }}
          >
            {subtitle}
          </Typography>
        )}
      </Box>
      {actions && (
        <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap sx={{ flexShrink: 0 }}>
          {actions}
        </Stack>
      )}
    </Stack>
  );
}
