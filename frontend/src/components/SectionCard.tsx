import type { ReactNode } from 'react';
import Box from '@mui/material/Box';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { MONO_FONT_FAMILY, getOctopusSurfaces } from '../theme/palette';

interface SectionCardProps {
  title: ReactNode;
  icon?: ReactNode;
  count?: number;
  action?: ReactNode;
  children: ReactNode;
}

export function SectionCard({ title, icon, count, action, children }: SectionCardProps) {
  return (
    <Card>
      <Box
        sx={{
          px: 2,
          py: 1.375,
          borderBottom: 1,
          borderColor: 'divider',
        }}
      >
        <Stack
          direction={{ xs: 'column', sm: 'row' }}
          justifyContent="space-between"
          alignItems={{ xs: 'flex-start', sm: 'center' }}
          spacing={1}
          flexWrap="wrap"
          useFlexGap
        >
          <Stack direction="row" spacing={1} alignItems="center" sx={{ minWidth: 0 }}>
            {icon}
            <Typography variant="subtitle1">{title}</Typography>
            {count !== undefined && (
              <Box
                component="span"
                sx={(theme) => ({
                  display: 'inline-flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  minWidth: 22,
                  height: 20,
                  px: 0.75,
                  borderRadius: '5px',
                  border: '1px solid',
                  borderColor: getOctopusSurfaces(theme).borderStrong,
                  bgcolor: getOctopusSurfaces(theme).recessed,
                  color: 'text.secondary',
                  fontFamily: MONO_FONT_FAMILY,
                  fontVariantNumeric: 'tabular-nums',
                  fontSize: '0.72rem',
                  fontWeight: 600,
                })}
              >
                {count}
              </Box>
            )}
          </Stack>
          {action && (
            <Stack
              direction="row"
              spacing={1}
              alignItems="center"
              flexWrap="wrap"
              useFlexGap
              sx={{ flexShrink: 0 }}
            >
              {action}
            </Stack>
          )}
        </Stack>
      </Box>
      <CardContent>{children}</CardContent>
    </Card>
  );
}
